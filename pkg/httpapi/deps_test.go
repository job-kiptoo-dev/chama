package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"chama/pkg/store"
)

// Obviously fake values.
const (
	testDatabaseURL = "postgres://user:fake-db-password@db.invalid:6543/postgres"
	testAppToken    = "test-app-token-0123456789abcdef-xyz"
)

func fullEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":        testDatabaseURL,
		"CALLBACK_PATH_TOKEN": testPathToken,
		"APP_API_TOKEN":       testAppToken,
		"DARAJA_SHORTCODE":    "600000",
	}
}

type depsEnv struct {
	deps    *Deps
	st      *store.Fake
	logs    *bytes.Buffer
	mu      sync.Mutex
	opens   int
	openErr error
}

func newDepsEnv(env map[string]string) *depsEnv {
	e := &depsEnv{st: store.NewFake(), logs: &bytes.Buffer{}}
	logger := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	factory := func(_ context.Context, url string) (store.Backend, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.opens++
		if e.openErr != nil {
			return nil, e.openErr
		}
		if url != testDatabaseURL {
			return nil, errors.New("unexpected database URL")
		}
		return e.st, nil
	}
	e.deps = NewDeps(func(k string) string { return env[k] }, factory, logger)
	return e
}

func TestDepsCallbacksAndRead(t *testing.T) {
	e := newDepsEnv(fullEnv())
	valid := fixture(t, "valid_v2.json")

	rec := httptest.NewRecorder()
	e.deps.Confirm(rec, httptest.NewRequest(http.MethodPost, "/api/c2b_confirm?token="+testPathToken, bytes.NewReader(valid)))
	if rec.Code != http.StatusOK || rec.Body.String() != confirmSuccessBody {
		t.Fatalf("confirm: got %d %q", rec.Code, rec.Body.String())
	}
	if e.st.Len() != 1 {
		t.Fatalf("rows = %d, want 1", e.st.Len())
	}

	rec = httptest.NewRecorder()
	e.deps.Validate(rec, httptest.NewRequest(http.MethodPost, "/api/c2b_validate?token="+testPathToken, bytes.NewReader(valid)))
	if rec.Code != http.StatusOK || rec.Body.String() != validateAcceptBody {
		t.Fatalf("validate: got %d %q", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/payments?month=2026-12", nil)
	req.Header.Set("Authorization", "Bearer "+testAppToken)
	rec = httptest.NewRecorder()
	e.deps.Payments(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("payments: got %d %q", rec.Code, rec.Body.String())
	}

	if e.opens != 1 {
		t.Errorf("store opened %d times, want 1", e.opens)
	}
}

func TestDepsInitErrors(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		openErr  error
		call     func(*Deps, http.ResponseWriter, *http.Request)
		wantBody string
		wantLog  string
	}{
		{
			name:     "callbacks missing token",
			env:      map[string]string{"DATABASE_URL": testDatabaseURL, "DARAJA_SHORTCODE": "600000", "APP_API_TOKEN": testAppToken},
			call:     (*Deps).Confirm,
			wantBody: internalErrorBody,
			wantLog:  "CALLBACK_PATH_TOKEN",
		},
		{
			name:     "validate missing database",
			env:      map[string]string{"CALLBACK_PATH_TOKEN": testPathToken, "DARAJA_SHORTCODE": "600000"},
			call:     (*Deps).Validate,
			wantBody: internalErrorBody,
			wantLog:  "DATABASE_URL",
		},
		{
			name:     "read short token",
			env:      map[string]string{"DATABASE_URL": testDatabaseURL, "APP_API_TOKEN": "too-short-secret"},
			call:     (*Deps).Payments,
			wantBody: readInternalBody,
			wantLog:  "APP_API_TOKEN",
		},
		{
			name:     "store open fails",
			env:      fullEnv(),
			openErr:  errors.New("store: create pool: boom"),
			call:     (*Deps).Payments,
			wantBody: readInternalBody,
			wantLog:  "boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDepsEnv(tt.env)
			e.openErr = tt.openErr
			for i := 0; i < 2; i++ {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/x?token="+testPathToken, strings.NewReader("{}"))
				req.Header.Set("Authorization", "Bearer "+testAppToken)
				tt.call(e.deps, rec, req)
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500", rec.Code)
				}
				if rec.Body.String() != tt.wantBody {
					t.Fatalf("body = %q, want generic %q", rec.Body.String(), tt.wantBody)
				}
			}
			logs := e.logs.String()
			if !strings.Contains(logs, tt.wantLog) {
				t.Errorf("logs %q missing %q", logs, tt.wantLog)
			}
			for _, secret := range []string{"fake-db-password", testPathToken, testAppToken, "too-short-secret"} {
				if strings.Contains(logs, secret) {
					t.Errorf("logs leak a secret value: %q", logs)
				}
			}
			if e.opens > 1 {
				t.Errorf("store opened %d times, want at most 1 (sync.Once)", e.opens)
			}
		})
	}
}

func TestDepsNilFactory(t *testing.T) {
	env := fullEnv()
	d := NewDeps(func(k string) string { return env[k] }, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	rec := httptest.NewRecorder()
	d.Confirm(rec, httptest.NewRequest(http.MethodPost, "/x?token="+testPathToken, strings.NewReader("{}")))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}

func TestHealth(t *testing.T) {
	tests := []struct {
		method     string
		wantStatus int
		wantBody   string
	}{
		{http.MethodGet, 200, healthBody},
		{http.MethodHead, 200, ""},
		{http.MethodPost, 405, "Method Not Allowed\n"},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Health(rec, httptest.NewRequest(tt.method, "/api/health", nil))
			if rec.Code != tt.wantStatus || rec.Body.String() != tt.wantBody {
				t.Fatalf("got %d %q, want %d %q", rec.Code, rec.Body.String(), tt.wantStatus, tt.wantBody)
			}
		})
	}
}

func TestDefaultDeps(t *testing.T) {
	if Default() == nil || Default() != Default() {
		t.Fatal("Default must return a stable non-nil Deps")
	}
}

// depsRegistryMux routes the registry endpoints to d, like pkg/server.
func depsRegistryMux(d *Deps) *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/payments", d.Payments)
	m.HandleFunc("GET /api/chama", d.Chama)
	m.HandleFunc("PUT /api/chama", d.PutChama)
	m.HandleFunc("GET /api/members", d.Members)
	m.HandleFunc("POST /api/members", d.CreateMember)
	m.HandleFunc("PATCH /api/members/{id}", d.UpdateMember)
	m.HandleFunc("PUT /api/payments/{trans_id}/link", d.SetLink)
	m.HandleFunc("DELETE /api/payments/{trans_id}/link", d.ClearLink)
	return m
}

func TestDepsRegistry(t *testing.T) {
	e := newDepsEnv(fullEnv())
	mux := depsRegistryMux(e.deps)
	valid := fixture(t, "valid_v2.json")
	rec := httptest.NewRecorder()
	e.deps.Confirm(rec, httptest.NewRequest(http.MethodPost, "/api/c2b_confirm?token="+testPathToken, bytes.NewReader(valid)))
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d", rec.Code)
	}

	steps := []struct {
		method, target, body string
		wantStatus           int
	}{
		{http.MethodGet, "/api/chama", "", http.StatusNotFound},
		{http.MethodPut, "/api/chama", `{"name":"Chama","monthly_contribution_cents":100000}`, http.StatusCreated},
		{http.MethodGet, "/api/chama", "", http.StatusOK},
		{http.MethodPost, "/api/members", `{"name":"John Doe"}`, http.StatusCreated},
		{http.MethodGet, "/api/members", "", http.StatusOK},
		{http.MethodPatch, "/api/members/1", `{"name":"John Kamau Doe"}`, http.StatusOK},
		{http.MethodPut, "/api/payments/RKTQDM7W6S/link", `{"member_id":1}`, http.StatusOK},
		{http.MethodGet, "/api/payments?month=2026-12", "", http.StatusOK},
		{http.MethodDelete, "/api/payments/RKTQDM7W6S/link", "", http.StatusNoContent},
	}
	for _, s := range steps {
		req := httptest.NewRequest(s.method, s.target, strings.NewReader(s.body))
		req.Header.Set("Authorization", "Bearer "+testAppToken)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != s.wantStatus {
			t.Fatalf("%s %s = %d %s, want %d", s.method, s.target, rec.Code, rec.Body.String(), s.wantStatus)
		}
	}
	ch, err := e.st.GetChama(context.Background())
	if err != nil || ch.ShortCode != "600000" {
		t.Errorf("chama short code from DARAJA_SHORTCODE: %+v, %v", ch, err)
	}
	if e.opens != 1 {
		t.Errorf("store opened %d times, want 1", e.opens)
	}
}

func TestDepsRegistryInitErrors(t *testing.T) {
	env := fullEnv()
	delete(env, "APP_API_TOKEN")
	e := newDepsEnv(env)
	mux := depsRegistryMux(e.deps)
	targets := []struct{ method, target string }{
		{http.MethodGet, "/api/chama"},
		{http.MethodPut, "/api/chama"},
		{http.MethodGet, "/api/members"},
		{http.MethodPost, "/api/members"},
		{http.MethodPatch, "/api/members/1"},
		{http.MethodPut, "/api/payments/RKTQDM7W6S/link"},
		{http.MethodDelete, "/api/payments/RKTQDM7W6S/link"},
	}
	for _, tt := range targets {
		req := httptest.NewRequest(tt.method, tt.target, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+testAppToken)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != readInternalBody {
			t.Errorf("%s %s = %d %q, want generic 500", tt.method, tt.target, rec.Code, rec.Body.String())
		}
	}
	if !strings.Contains(e.logs.String(), "APP_API_TOKEN") {
		t.Errorf("logs %q do not name APP_API_TOKEN", e.logs.String())
	}
	if e.opens != 0 {
		t.Errorf("store opened %d times despite invalid config", e.opens)
	}
}

func TestDepsRegistryNoShortcode(t *testing.T) {
	env := fullEnv()
	delete(env, "DARAJA_SHORTCODE")
	e := newDepsEnv(env)
	req := httptest.NewRequest(http.MethodPut, "/api/chama", strings.NewReader(`{"name":"Chama","monthly_contribution_cents":null}`))
	req.Header.Set("Authorization", "Bearer "+testAppToken)
	rec := httptest.NewRecorder()
	depsRegistryMux(e.deps).ServeHTTP(rec, req)
	assertErrorCode(t, rec, http.StatusServiceUnavailable, codeNotConfigured)
}
