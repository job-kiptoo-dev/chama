package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func recordingHandler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, name+" token="+r.URL.Query().Get("token")); err != nil {
			panic(err)
		}
	}
}

func TestNewMux(t *testing.T) {
	h := handlers{
		Confirm:  recordingHandler("confirm"),
		Validate: recordingHandler("validate"),
		Payments: recordingHandler("payments"),
		Health:   recordingHandler("health"),
	}
	static := http.FS(fstest.MapFS{"index.html": {Data: []byte("<h1>Chama</h1>")}})
	mux := newMux(h, static)

	tests := []struct {
		method     string
		target     string
		wantStatus int
		wantBody   string
	}{
		{http.MethodPost, "/hooks/c2b/abc123/confirmation", 200, "confirm token=abc123"},
		{http.MethodPost, "/hooks/c2b/abc123/confirmation?token=evil", 200, "confirm token=abc123"},
		{http.MethodPost, "/hooks/c2b/def456/validation", 200, "validate token=def456"},
		{http.MethodGet, "/hooks/c2b/abc123/confirmation", 404, ""}, // falls through to static files
		{http.MethodGet, "/api/payments?month=2026-12", 200, "payments token="},
		{http.MethodGet, "/api/health", 200, "health token="},
		{http.MethodGet, "/", 200, "<h1>Chama</h1>"},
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

func TestListenAddr(t *testing.T) {
	tests := []struct {
		port string
		want string
	}{
		{"", ":8080"},
		{"9090", ":9090"},
	}
	for _, tt := range tests {
		got := listenAddr(func(k string) string {
			if k == "PORT" {
				return tt.port
			}
			return ""
		})
		if got != tt.want {
			t.Errorf("listenAddr(%q) = %q, want %q", tt.port, got, tt.want)
		}
	}
}
