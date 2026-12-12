package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"chama/pkg/httpapi"
)

const (
	testIndex = "<h1>Chama</h1>"
	testAPK   = "PK\x03\x04apk-bytes"
)

func recordingHandler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, name+" token="+r.URL.Query().Get("token")); err != nil {
			panic(err)
		}
	}
}

// pathHandler records its name and the given path values.
func pathHandler(name string, keys ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := name
		for _, k := range keys {
			out += " " + k + "=" + r.PathValue(k)
		}
		if _, err := io.WriteString(w, out); err != nil {
			panic(err)
		}
	}
}

func testHandlers() Handlers {
	return Handlers{
		Confirm:  recordingHandler("confirm"),
		Validate: recordingHandler("validate"),
		Payments: recordingHandler("payments"),
		Health:   recordingHandler("health"),

		Chama:        pathHandler("chama"),
		PutChama:     pathHandler("put-chama"),
		Members:      pathHandler("members"),
		CreateMember: pathHandler("create-member"),
		UpdateMember: pathHandler("update-member", "id"),
		SetLink:      pathHandler("set-link", "trans_id"),
		ClearLink:    pathHandler("clear-link", "trans_id"),
	}
}

func testFS(withAPK bool) fstest.MapFS {
	m := fstest.MapFS{"index.html": {Data: []byte(testIndex)}}
	if withAPK {
		m[apkName] = &fstest.MapFile{Data: []byte(testAPK)}
	}
	return m
}

func TestNewMux(t *testing.T) {
	mux := NewMux(testHandlers(), testFS(false))

	tests := []struct {
		method     string
		target     string
		wantStatus int
		wantBody   string
	}{
		{http.MethodPost, "/hooks/c2b/abc123/confirmation", 200, "confirm token=abc123"},
		{http.MethodPost, "/hooks/c2b/abc123/confirmation?token=evil", 200, "confirm token=abc123"},
		{http.MethodPost, "/hooks/c2b/def456/validation", 200, "validate token=def456"},
		{http.MethodPost, "/hooks/c2b/def456/validation?token=evil", 200, "validate token=def456"},
		{http.MethodGet, "/hooks/c2b/abc123/confirmation", 404, ""}, // falls through to static files
		{http.MethodGet, "/api/payments?month=2026-12", 200, "payments token="},
		{http.MethodGet, "/api/health", 200, "health token="},
		{http.MethodGet, "/api/chama", 200, "chama"},
		{http.MethodPut, "/api/chama", 200, "put-chama"},
		{http.MethodPost, "/api/chama", 405, ""},
		{http.MethodDelete, "/api/chama", 405, ""},
		{http.MethodGet, "/api/members?include_archived=true", 200, "members"},
		{http.MethodPost, "/api/members", 200, "create-member"},
		{http.MethodPut, "/api/members", 405, ""},
		{http.MethodPatch, "/api/members/42", 200, "update-member id=42"},
		{http.MethodPut, "/api/members/42", 405, ""},
		{http.MethodPatch, "/api/members/42/x", 405, ""}, // GET / catch-all matches the path
		{http.MethodPut, "/api/payments/RKTQDM7W6S/link", 200, "set-link trans_id=RKTQDM7W6S"},
		{http.MethodDelete, "/api/payments/RKTQDM7W6S/link", 200, "clear-link trans_id=RKTQDM7W6S"},
		{http.MethodGet, "/api/payments/RKTQDM7W6S/link", 404, ""}, // static files, never SetLink
		{http.MethodPost, "/api/payments/RKTQDM7W6S/link", 405, ""},
		{http.MethodPost, "/api/payments", 405, ""},
		{http.MethodHead, "/api/health", 200, ""},
		{http.MethodGet, "/", 200, testIndex},
		{http.MethodPost, "/", 405, ""},
		{http.MethodGet, "/missing.txt", 404, ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.target, strings.NewReader("{}")))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestAPK(t *testing.T) {
	tests := []struct {
		name       string
		withAPK    bool
		method     string
		rangeHdr   string
		wantStatus int
		wantBody   string
		wantAPKHdr bool
	}{
		{"present", true, http.MethodGet, "", 200, testAPK, true},
		{"head", true, http.MethodHead, "", 200, "", true},
		{"range", true, http.MethodGet, "bytes=0-3", 206, testAPK[:4], true},
		{"missing", false, http.MethodGet, "", 404, "", false},
		{"missing head", false, http.MethodHead, "", 404, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := NewMux(testHandlers(), testFS(tt.withAPK))
			req := httptest.NewRequest(tt.method, "/chama.apk", nil)
			if tt.rangeHdr != "" {
				req.Header.Set("Range", tt.rangeHdr)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == 200 || tt.wantStatus == 206 {
				if got := rec.Body.String(); got != tt.wantBody {
					t.Fatalf("body = %q, want %q", got, tt.wantBody)
				}
			}
			ct := rec.Header().Get("Content-Type")
			cd := rec.Header().Get("Content-Disposition")
			if tt.wantAPKHdr {
				if ct != apkContentType {
					t.Errorf("Content-Type = %q, want %q", ct, apkContentType)
				}
				if cd != `attachment; filename="chama.apk"` {
					t.Errorf("Content-Disposition = %q", cd)
				}
				return
			}
			if cd != "" {
				t.Errorf("Content-Disposition = %q, want none", cd)
			}
			if ct == apkContentType {
				t.Errorf("Content-Type = %q on a missing APK", ct)
			}
		})
	}
}

// errFS fails every Open with a non-ErrNotExist error.
type errFS struct{}

func (errFS) Open(string) (fs.File, error) { return nil, errors.New("disk on fire") }

func TestAPKStatError(t *testing.T) {
	mux := NewMux(testHandlers(), errFS{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/chama.apk", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "" {
		t.Errorf("Content-Disposition = %q, want none", cd)
	}
	if strings.Contains(rec.Body.String(), "disk on fire") {
		t.Errorf("body leaks the error: %q", rec.Body.String())
	}
}

func TestAPKDoesNotShadowIndex(t *testing.T) {
	mux := NewMux(testHandlers(), testFS(true))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != testIndex {
		t.Fatalf("GET / = %d %q, want 200 %q", rec.Code, rec.Body.String(), testIndex)
	}
}

func TestListenAddr(t *testing.T) {
	tests := []struct {
		port        string
		defaultPort string
		want        string
	}{
		{"", "8080", ":8080"},
		{"", "3000", ":3000"},
		{"9090", "8080", ":9090"},
		{"9090", "3000", ":9090"},
	}
	for _, tt := range tests {
		got := ListenAddr(func(k string) string {
			if k == "PORT" {
				return tt.port
			}
			return ""
		}, tt.defaultPort)
		if got != tt.want {
			t.Errorf("ListenAddr(%q, %q) = %q, want %q", tt.port, tt.defaultPort, got, tt.want)
		}
	}
}

func TestServeShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: NewMux(testHandlers(), testFS(false)), ReadHeaderTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln, 5*time.Second) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

func TestServeListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second}
	if err := Serve(context.Background(), srv, ln, time.Second); err == nil {
		t.Fatal("Serve on a closed listener returned nil, want error")
	}
}

func TestNew(t *testing.T) {
	h := http.NewServeMux()
	srv := New(":1234", h)
	if srv.Addr != ":1234" {
		t.Errorf("Addr = %q, want %q", srv.Addr, ":1234")
	}
	if srv.Handler != h {
		t.Error("Handler not set to the given handler")
	}
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want 10s", srv.ReadHeaderTimeout)
	}
	if srv.BaseContext != nil {
		t.Error("BaseContext is set; request contexts must not follow the shutdown signal")
	}
}

// TestServeDrainsInFlightRequest checks that cancelling Serve's ctx (the
// SIGTERM path) neither cancels an in-flight request's context nor drops
// its response: Shutdown must drain it.
func TestServeDrainsInFlightRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	ctxErr := make(chan error, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		ctxErr <- r.Context().Err()
		w.WriteHeader(http.StatusOK)
	})
	srv := New("", h)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln, 5*time.Second) }()

	type result struct {
		status int
		err    error
	}
	respCh := make(chan result, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			respCh <- result{err: err}
			return
		}
		respCh <- result{status: resp.StatusCode, err: resp.Body.Close()}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	// Give Serve a moment to enter Shutdown before releasing the handler,
	// so the request is genuinely in flight during shutdown.
	time.Sleep(50 * time.Millisecond)
	close(release)

	select {
	case err := <-ctxErr:
		if err != nil {
			t.Errorf("handler saw r.Context().Err() = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not finish")
	}

	select {
	case res := <-respCh:
		if res.err != nil {
			t.Fatalf("GET: %v", res.err)
		}
		if res.status != http.StatusOK {
			t.Errorf("status = %d, want 200", res.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not get a response")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

// TestFromDepsRegistryRoutes checks every new route reaches Deps: without
// configuration each answers the read API's generic 500.
func TestFromDepsRegistryRoutes(t *testing.T) {
	d := httpapi.NewDeps(func(string) string { return "" }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := FromDeps(d)
	for name, f := range map[string]http.HandlerFunc{
		"Chama": h.Chama, "PutChama": h.PutChama, "Members": h.Members, "CreateMember": h.CreateMember,
		"UpdateMember": h.UpdateMember, "SetLink": h.SetLink, "ClearLink": h.ClearLink,
	} {
		if f == nil {
			t.Errorf("FromDeps left %s nil", name)
		}
	}
	mux := NewMux(h, testFS(false))
	for _, rt := range []struct{ method, target string }{
		{http.MethodGet, "/api/chama"},
		{http.MethodPut, "/api/chama"},
		{http.MethodGet, "/api/members"},
		{http.MethodPost, "/api/members"},
		{http.MethodPatch, "/api/members/1"},
		{http.MethodPut, "/api/payments/RKTQDM7W6S/link"},
		{http.MethodDelete, "/api/payments/RKTQDM7W6S/link"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.target, strings.NewReader("{}")))
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"internal error"}` {
			t.Errorf("%s %s = %d %q, want generic 500", rt.method, rt.target, rec.Code, rec.Body.String())
		}
	}
}
