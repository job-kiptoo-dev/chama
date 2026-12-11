// Command devserver runs the API and landing page locally on :8080 (or
// $PORT). It reads configuration from the process environment only.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"chama/pkg/httpapi"
)

const (
	defaultPort     = "8080"
	publicDir       = "public"
	shutdownTimeout = 10 * time.Second
)

// handlers are the endpoints the mux wires up.
type handlers struct {
	Confirm  http.HandlerFunc
	Validate http.HandlerFunc
	Payments http.HandlerFunc
	Health   http.HandlerFunc
}

func main() {
	if err := run(); err != nil {
		slog.Error("devserver failed", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	d := httpapi.Default()
	h := handlers{Confirm: d.Confirm, Validate: d.Validate, Payments: d.Payments, Health: httpapi.Health}
	srv := &http.Server{
		Addr:              listenAddr(os.Getenv),
		Handler:           newMux(h, http.Dir(publicDir)),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("devserver listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	slog.Info("devserver shutting down")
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

// listenAddr returns ":$PORT", defaulting to :8080.
func listenAddr(lookup func(string) string) string {
	port := lookup("PORT")
	if port == "" {
		port = defaultPort
	}
	return ":" + port
}

// newMux mirrors the Vercel routing: the /hooks rewrites, the API functions
// and static files from static at /.
func newMux(h handlers, static http.FileSystem) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("POST /hooks/c2b/{token}/confirmation", withPathToken(h.Confirm))
	mux.Handle("POST /hooks/c2b/{token}/validation", withPathToken(h.Validate))
	mux.Handle("GET /api/payments", h.Payments)
	mux.Handle("GET /api/health", h.Health)
	mux.Handle("/", http.FileServer(static))
	return mux
}

// withPathToken copies the {token} path value into the `token` query
// parameter, like the vercel.json rewrite does.
func withPathToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		q := r2.URL.Query()
		q.Set("token", r.PathValue("token"))
		r2.URL.RawQuery = q.Encode()
		next(w, r2)
	}
}
