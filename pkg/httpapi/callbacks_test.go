package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"chama/pkg/payments"
	"chama/pkg/store"
)

// Obviously fake test token.
const testPathToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "daraja", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

type callbackEnv struct {
	h    *Callbacks
	st   *store.Fake
	logs *bytes.Buffer
}

func newCallbackEnv(token string) callbackEnv {
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	st := store.NewFake()
	return callbackEnv{h: NewCallbacks(st, token, []string{"600000"}, logger), st: st, logs: logs}
}

func callbackRequest(method, token string, body io.Reader) *http.Request {
	target := "/api/c2b_confirm"
	if token != "" {
		target += "?token=" + token
	}
	return httptest.NewRequest(method, target, body)
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestConfirm(t *testing.T) {
	valid := fixture(t, "valid_v2.json")
	tests := []struct {
		name       string
		token      string // configured token
		method     string
		reqToken   string
		body       io.Reader
		storeErr   error
		wantStatus int
		wantBody   string
		wantRows   int
		wantLog    string
	}{
		{name: "GET not allowed", method: http.MethodGet, reqToken: testPathToken, body: http.NoBody, wantStatus: 405},
		{name: "PUT not allowed", method: http.MethodPut, reqToken: testPathToken, body: bytes.NewReader(valid), wantStatus: 405},
		{name: "missing token", method: http.MethodPost, body: bytes.NewReader(valid), wantStatus: 404, wantLog: "bad token"},
		{name: "wrong token", method: http.MethodPost, reqToken: strings.Repeat("f", 64), body: bytes.NewReader(valid), wantStatus: 404},
		{name: "unconfigured token rejects all", token: "-", method: http.MethodPost, reqToken: "", body: bytes.NewReader(valid), wantStatus: 404},
		{
			name: "body too large", method: http.MethodPost, reqToken: testPathToken,
			body:       bytes.NewReader(bytes.Repeat([]byte(" "), MaxCallbackBytes+1)),
			wantStatus: 400, wantBody: invalidPayloadBody, wantLog: "body too large",
		},
		{name: "body read error", method: http.MethodPost, reqToken: testPathToken, body: errReader{}, wantStatus: 400, wantLog: "read body failed"},
		{name: "malformed JSON", method: http.MethodPost, reqToken: testPathToken, body: strings.NewReader(`{"TransID":`), wantStatus: 400, wantBody: invalidPayloadBody, wantLog: "malformed JSON"},
		{name: "missing TransID", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(fixture(t, "missing_trans_id.json")), wantStatus: 400, wantBody: invalidPayloadBody, wantLog: "TransID"},
		{name: "bad amount", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(fixture(t, "bad_amount.json")), wantStatus: 400, wantBody: invalidPayloadBody, wantLog: "TransAmount"},
		{
			name: "disallowed shortcode acknowledged not stored", method: http.MethodPost, reqToken: testPathToken,
			body: bytes.NewReader(fixture(t, "wrong_shortcode.json")), wantStatus: 200, wantBody: confirmSuccessBody,
			wantLog: "level=WARN msg=\"c2b confirmation for disallowed shortcode ignored\"",
		},
		{name: "store error", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(valid), storeErr: errors.New("db down"), wantStatus: 500, wantBody: internalErrorBody},
		{name: "success", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(valid), wantStatus: 200, wantBody: confirmSuccessBody, wantRows: 1, wantLog: "c2b payment stored"},
		{name: "extra fields accepted", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(fixture(t, "extra_fields.json")), wantStatus: 200, wantBody: confirmSuccessBody, wantRows: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := testPathToken
			switch tt.token {
			case "-":
				token = ""
			case "":
			default:
				token = tt.token
			}
			env := newCallbackEnv(token)
			env.st.InsertErr = tt.storeErr

			rec := httptest.NewRecorder()
			env.h.Confirm(rec, callbackRequest(tt.method, tt.reqToken, tt.body))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantBody != "" {
				if got := rec.Body.String(); got != tt.wantBody {
					t.Errorf("body = %q, want %q", got, tt.wantBody)
				}
				if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
					t.Errorf("Content-Type = %q", ct)
				}
			}
			if tt.wantStatus == 405 && rec.Header().Get("Allow") != http.MethodPost {
				t.Errorf("Allow = %q, want POST", rec.Header().Get("Allow"))
			}
			if env.st.Len() != tt.wantRows {
				t.Errorf("rows = %d, want %d", env.st.Len(), tt.wantRows)
			}
			logs := env.logs.String()
			if tt.wantLog != "" && !strings.Contains(logs, tt.wantLog) {
				t.Errorf("logs %q missing %q", logs, tt.wantLog)
			}
			for _, leak := range []string{testPathToken, "2547 *****", "JOHN", "1e3"} {
				if strings.Contains(logs, leak) {
					t.Errorf("logs leak %q: %s", leak, logs)
				}
			}
		})
	}
}

func TestConfirmStoresRawBody(t *testing.T) {
	env := newCallbackEnv(testPathToken)
	body := fixture(t, "valid_v2.json")
	rec := httptest.NewRecorder()
	env.h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	raw, ok := env.st.Raw("RKTQDM7W6S")
	if !ok || !bytes.Equal(raw, body) {
		t.Fatalf("raw body not stored verbatim")
	}
}

func TestConfirmRepeatedCallbackStoresOneRow(t *testing.T) {
	env := newCallbackEnv(testPathToken)
	body := fixture(t, "valid_v2.json")
	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		env.h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, bytes.NewReader(body)))
		if rec.Code != http.StatusOK || rec.Body.String() != confirmSuccessBody {
			t.Fatalf("attempt %d: status %d body %q", i+1, rec.Code, rec.Body.String())
		}
	}
	if env.st.Len() != 1 {
		t.Fatalf("rows = %d, want exactly 1", env.st.Len())
	}
	if !strings.Contains(env.logs.String(), "c2b duplicate confirmation ignored") {
		t.Errorf("duplicate not logged: %s", env.logs.String())
	}
}

func TestValidate(t *testing.T) {
	valid := fixture(t, "valid_v2.json")
	tests := []struct {
		name       string
		method     string
		reqToken   string
		body       io.Reader
		wantStatus int
		wantBody   string
	}{
		{name: "GET not allowed", method: http.MethodGet, reqToken: testPathToken, body: http.NoBody, wantStatus: 405},
		{name: "wrong token", method: http.MethodPost, reqToken: "nope", body: bytes.NewReader(valid), wantStatus: 404},
		{name: "body too large", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(bytes.Repeat([]byte(" "), MaxCallbackBytes+1)), wantStatus: 400, wantBody: invalidPayloadBody},
		{name: "valid accepted", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(valid), wantStatus: 200, wantBody: validateAcceptBody},
		{name: "malformed still accepted", method: http.MethodPost, reqToken: testPathToken, body: strings.NewReader(`not json`), wantStatus: 200, wantBody: validateAcceptBody},
		{name: "wrong shortcode accepted", method: http.MethodPost, reqToken: testPathToken, body: bytes.NewReader(fixture(t, "wrong_shortcode.json")), wantStatus: 200, wantBody: validateAcceptBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newCallbackEnv(testPathToken)
			rec := httptest.NewRecorder()
			env.h.Validate(rec, callbackRequest(tt.method, tt.reqToken, tt.body))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
			if env.st.Len() != 0 {
				t.Errorf("validate stored %d rows", env.st.Len())
			}
		})
	}
}

func TestNewCallbacksNilLogger(t *testing.T) {
	h := NewCallbacks(store.NewFake(), testPathToken, nil, nil)
	if h.log == nil {
		t.Fatal("nil logger not defaulted")
	}
}

func TestConfirmSanitisesUnsafeRawBody(t *testing.T) {
	tests := []struct {
		fixture   string
		transID   string
		wantFirst string
		wantName  string
	}{
		{fixture: "nul_first_name.json", transID: "RKTQDM7W7A", wantFirst: "PETER", wantName: "Peter Otieno"},
		{fixture: "lone_surrogate.json", transID: "RKTQDM7W7B", wantFirst: "GRACE", wantName: "Grace Aki\uFFFDnyi"},
		{fixture: "invalid_utf8_name.json", transID: "RKTQDM7W7C", wantFirst: "ALICE", wantName: "Alice Mu\uFFFD\uFFFD Njeri"},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			env := newCallbackEnv(testPathToken)
			rec := httptest.NewRecorder()
			env.h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, bytes.NewReader(fixture(t, tt.fixture))))
			if rec.Code != http.StatusOK || rec.Body.String() != confirmSuccessBody {
				t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
			}

			raw, ok := env.st.Raw(tt.transID)
			if !ok {
				t.Fatal("payment not stored")
			}
			if !json.Valid(raw) || !utf8.Valid(raw) {
				t.Errorf("stored raw not valid UTF-8 JSON: %q", raw)
			}
			for _, bad := range []string{`\u0000`, `\ud800`, "\x00"} {
				if bytes.Contains(raw, []byte(bad)) {
					t.Errorf("stored raw contains %q: %q", bad, raw)
				}
			}

			list, err := env.st.ListRange(context.Background(), time.Date(2026, 12, 1, 0, 0, 0, 0, payments.EAT), time.Date(2027, 1, 1, 0, 0, 0, 0, payments.EAT), 10)
			if err != nil || len(list) != 1 {
				t.Fatalf("ListRange = %d rows, err %v", len(list), err)
			}
			p := list[0]
			if p.FirstName != tt.wantFirst || p.PayerName != tt.wantName {
				t.Errorf("FirstName %q PayerName %q, want %q %q", p.FirstName, p.PayerName, tt.wantFirst, tt.wantName)
			}
			for _, f := range []string{p.TransactionType, p.BillRef, p.FirstName, p.MiddleName, p.LastName, p.PayerName, p.PayerKey, p.MSISDN} {
				if strings.ContainsRune(f, 0) || !utf8.ValidString(f) {
					t.Errorf("text field %q not text-column safe", f)
				}
			}

			logs := env.logs.String()
			if !strings.Contains(logs, "level=WARN msg=\"c2b confirmation raw body sanitised for storage\" trans_id="+tt.transID) {
				t.Errorf("sanitise warning missing: %s", logs)
			}
			for _, leak := range []string{tt.wantFirst, "2547 *****", "ACC"} {
				if strings.Contains(logs, leak) {
					t.Errorf("logs leak %q: %s", leak, logs)
				}
			}
		})
	}
}

func TestConfirmRejectsKeyCollisionAfterSanitising(t *testing.T) {
	// The typed columns read "TransAmount":"1"; the raw copy must never be
	// able to show the colliding "1000" instead.
	body := `{"TransactionType":"Pay Bill","TransID":"RKTQDM7W7D","TransTime":"20261201090000",` +
		`"TransAmount":"1","TransAmount\u0000":"1000","BusinessShortCode":"600000","MSISDN":"2547 ***** 126","FirstName":"JOHN"}`
	env := newCallbackEnv(testPathToken)
	rec := httptest.NewRecorder()
	env.h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest || rec.Body.String() != invalidPayloadBody {
		t.Fatalf("status %d body %q, want 400 %q", rec.Code, rec.Body.String(), invalidPayloadBody)
	}
	if env.st.Len() != 0 {
		t.Fatalf("rows = %d, want 0", env.st.Len())
	}
	logs := env.logs.String()
	if !strings.Contains(logs, `msg="c2b confirmation rejected" reason="raw body not storable"`) {
		t.Errorf("rejection not logged: %s", logs)
	}
	for _, leak := range []string{"1000", "JOHN", "2547 *****", "TransAmount"} {
		if strings.Contains(logs, leak) {
			t.Errorf("logs leak %q: %s", leak, logs)
		}
	}
}

func TestConfirmCleanBodyNotSanitised(t *testing.T) {
	env := newCallbackEnv(testPathToken)
	rec := httptest.NewRecorder()
	env.h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, bytes.NewReader(fixture(t, "valid_v2.json"))))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(env.logs.String(), "sanitised") {
		t.Errorf("clean body logged as sanitised: %s", env.logs.String())
	}
}

// blockingStore blocks every call until its context is done.
type blockingStore struct{}

func (blockingStore) InsertIfAbsent(ctx context.Context, _ payments.Payment, _ []byte) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func (blockingStore) ListRange(ctx context.Context, _, _ time.Time, _ int) ([]payments.Payment, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestConfirmStoreTimeout(t *testing.T) {
	logs := &bytes.Buffer{}
	h := NewCallbacks(blockingStore{}, testPathToken, []string{"600000"}, slog.New(slog.NewTextHandler(logs, nil)))
	if h.timeout != storeTimeout {
		t.Fatalf("default timeout = %v, want %v", h.timeout, storeTimeout)
	}
	h.timeout = 20 * time.Millisecond

	rec := httptest.NewRecorder()
	h.Confirm(rec, callbackRequest(http.MethodPost, testPathToken, bytes.NewReader(fixture(t, "valid_v2.json"))))
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != internalErrorBody {
		t.Fatalf("status %d body %q, want 500 %q", rec.Code, rec.Body.String(), internalErrorBody)
	}
	if !strings.Contains(logs.String(), context.DeadlineExceeded.Error()) {
		t.Errorf("deadline not logged: %s", logs.String())
	}
}
