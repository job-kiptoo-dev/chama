package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chama/pkg/server"
)

func TestStaticFSHasIndex(t *testing.T) {
	static, err := staticFS()
	if err != nil {
		t.Fatalf("staticFS: %v", err)
	}
	data, err := fs.ReadFile(static, "index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("embedded index.html is empty")
	}
}

func TestEmbeddedLandingPage(t *testing.T) {
	static, err := staticFS()
	if err != nil {
		t.Fatalf("staticFS: %v", err)
	}
	noop := func(http.ResponseWriter, *http.Request) {}
	h := server.Handlers{
		Confirm: noop, Validate: noop, Payments: noop, Health: noop,
		Chama: noop, PutChama: noop, Members: noop, CreateMember: noop,
		UpdateMember: noop, SetLink: noop, ClearLink: noop,
	}
	mux := server.NewMux(h, static)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Download for Android") {
		t.Fatal(`GET / body does not contain "Download for Android"`)
	}
}
