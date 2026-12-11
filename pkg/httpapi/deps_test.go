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
	factory := func(_ context.Context, url string) (store.Store, error) {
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
