// Package server builds the single HTTP server that runs both locally
// (cmd/devserver) and on Vercel (the root main.go, Go preset): the Daraja
// callback hooks, the read API, the chama/member registry API, the health
// check, the APK download and the static landing page.
package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	"chama/pkg/httpapi"
)

const (
	apkName               = "chama.apk"
	apkContentType        = "application/vnd.android.package-archive"
	apkContentDisposition = `attachment; filename="chama.apk"`
	tokenParam            = "token"
	readHeaderTimeout     = 10 * time.Second
)

// Handlers are the endpoints NewMux wires up.
type Handlers struct {
	Confirm  http.HandlerFunc
	Validate http.HandlerFunc
	Payments http.HandlerFunc
	Health   http.HandlerFunc

	Chama        http.HandlerFunc
	PutChama     http.HandlerFunc
	Members      http.HandlerFunc
	CreateMember http.HandlerFunc
	UpdateMember http.HandlerFunc
	SetLink      http.HandlerFunc
	ClearLink    http.HandlerFunc
}

// FromDeps returns the handlers backed by d. Health never touches d.
func FromDeps(d *httpapi.Deps) Handlers {
	return Handlers{
		Confirm:  d.Confirm,
		Validate: d.Validate,
		Payments: d.Payments,
		Health:   httpapi.Health,

		Chama:        d.Chama,
		PutChama:     d.PutChama,
		Members:      d.Members,
		CreateMember: d.CreateMember,
		UpdateMember: d.UpdateMember,
		SetLink:      d.SetLink,
		ClearLink:    d.ClearLink,
	}
}

// NewMux routes the callback hooks, the API, the APK download and static
// files from static at /.
func NewMux(h Handlers, static fs.FS) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /hooks/c2b/{token}/confirmation", withPathToken(h.Confirm))
	mux.Handle("POST /hooks/c2b/{token}/validation", withPathToken(h.Validate))
	mux.Handle("GET /api/payments", h.Payments)
	mux.Handle("GET /api/chama", h.Chama)
	mux.Handle("PUT /api/chama", h.PutChama)
	mux.Handle("GET /api/members", h.Members)
	mux.Handle("POST /api/members", h.CreateMember)
	mux.Handle("PATCH /api/members/{id}", h.UpdateMember)
	mux.Handle("PUT /api/payments/{trans_id}/link", h.SetLink)
	mux.Handle("DELETE /api/payments/{trans_id}/link", h.ClearLink)
	mux.Handle("GET /api/health", h.Health)
	mux.Handle("GET /"+apkName, apkHandler(static))
	mux.Handle("GET /", http.FileServerFS(static))
	return mux
}

// New returns the HTTP server shared by cmd/devserver and the root main.go.
// It deliberately leaves BaseContext unset: request contexts must not be
// tied to the shutdown signal, or in-flight callbacks (e.g. the Daraja
// confirmation's store insert) would be cancelled mid-write instead of
// being drained by srv.Shutdown in Serve.
func New(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

// ListenAddr returns ":$PORT", or ":"+defaultPort when PORT is empty.
func ListenAddr(lookup func(string) string, defaultPort string) string {
	port := lookup("PORT")
	if port == "" {
		port = defaultPort
	}
	return ":" + port
}

// Serve runs srv on ln until ctx is cancelled, then shuts it down gracefully
// within shutdownTimeout. It returns nil after a clean shutdown.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener, shutdownTimeout time.Duration) error {
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	slog.Info("server shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// withPathToken copies the {token} path value into the `token` query
// parameter the callback handlers read, overriding any client-supplied one.
func withPathToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		q := r2.URL.Query()
		q.Set(tokenParam, r.PathValue(tokenParam))
		r2.URL.RawQuery = q.Encode()
		next(w, r2)
	}
}

// apkHandler serves chama.apk from static as an Android package download.
// A missing file is a plain 404 without the download headers.
func apkHandler(static fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(static, apkName); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			slog.Error("apk stat failed", "error", err.Error())
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", apkContentType)
		w.Header().Set("Content-Disposition", apkContentDisposition)
		http.ServeFileFS(w, r, static, apkName)
	}
}
