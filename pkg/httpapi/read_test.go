package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chama/pkg/payments"
	"chama/pkg/store"
)

var update = flag.Bool("update", false, "rewrite golden files")

// Obviously fake test token (>= 32 chars).
const testAPIToken = "test-api-token-0000000000000000000000"

// fixedNow is 2026-12-15 12:00 EAT.
var fixedNow = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func seedPayment(t *testing.T, st *store.Fake, id, first, last string, cents int64, at time.Time) {
	t.Helper()
	name, key := payments.NormalizeName(first, "", last)
	p := payments.Payment{
		TransID: id, TransactionType: "Buy Goods", AmountCents: cents, TransTime: at,
		ShortCode: "600000", FirstName: first, LastName: last, PayerName: name, PayerKey: key,
	}
	if _, err := st.InsertIfAbsent(context.Background(), p, []byte(`{}`)); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func getPayments(h *Read, query, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/payments"+query, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.Payments(rec, req)
	return rec
}

func TestPaymentsAuth(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		auth       string
		wantStatus int
	}{
		{name: "missing header", configured: testAPIToken, auth: "", wantStatus: 401},
		{name: "wrong scheme", configured: testAPIToken, auth: "Basic " + testAPIToken, wantStatus: 401},
		{name: "wrong token", configured: testAPIToken, auth: "Bearer " + testAPIToken + "x", wantStatus: 401},
		{name: "bearer only", configured: testAPIToken, auth: "Bearer ", wantStatus: 401},
		{name: "unconfigured token rejects empty bearer", configured: "", auth: "Bearer ", wantStatus: 401},
		{name: "unconfigured token rejects anything", configured: "", auth: "Bearer x", wantStatus: 401},
		{name: "valid", configured: testAPIToken, auth: "Bearer " + testAPIToken, wantStatus: 200},
		{name: "case-insensitive scheme", configured: testAPIToken, auth: "bearer " + testAPIToken, wantStatus: 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewRead(store.NewFake(), store.NewFake(), tt.configured, func() time.Time { return fixedNow }, quietLogger())
			rec := getPayments(h, "", tt.auth)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == 401 {
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("WWW-Authenticate = %q, want Bearer", got)
				}
				if rec.Body.String() != unauthorizedBody {
					t.Errorf("body = %q", rec.Body.String())
				}
			}
		})
	}
}

func TestPaymentsErrors(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		query      string
		listErr    error
		wantStatus int
		wantBody   string
	}{
		{name: "POST not allowed", method: http.MethodPost, wantStatus: 405},
		{name: "bad month", method: http.MethodGet, query: "?month=2026-13", wantStatus: 400},
		{name: "from after to", method: http.MethodGet, query: "?from=2026-12-10&to=2026-12-01", wantStatus: 400},
		{name: "span too long", method: http.MethodGet, query: "?from=2025-01-01&to=2026-12-31", wantStatus: 400},
		{name: "store error", method: http.MethodGet, listErr: errors.New("db down"), wantStatus: 500, wantBody: readInternalBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := store.NewFake()
			st.ListErr = tt.listErr
			h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
			req := httptest.NewRequest(tt.method, "/api/payments"+tt.query, nil)
			req.Header.Set("Authorization", "Bearer "+testAPIToken)
			rec := httptest.NewRecorder()
			h.Payments(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
			if tt.wantStatus == 400 {
				var e errorResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error == "" {
					t.Errorf("400 body not an error object: %q", rec.Body.String())
				}
			}
		})
	}
}

func TestPaymentsCap(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, payments.EAT)
	tests := []struct {
		name       string
		rows       int
		wantStatus int
	}{
		{name: "exactly cap", rows: MaxPaymentsPerResponse, wantStatus: 200},
		{name: "cap plus one", rows: MaxPaymentsPerResponse + 1, wantStatus: 422},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := store.NewFake()
			for i := 0; i < tt.rows; i++ {
				seedPayment(t, st, fmt.Sprintf("CAP%07d", i), "member", "", 100, base.Add(time.Duration(i)*time.Second))
			}
			h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
			rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == 422 && rec.Body.String() != rangeTooLargeBody {
				t.Errorf("body = %q", rec.Body.String())
			}
			if tt.wantStatus == 200 {
				var resp PaymentsResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatal(err)
				}
				if resp.Count != MaxPaymentsPerResponse || len(resp.Payments) != MaxPaymentsPerResponse {
					t.Errorf("count = %d, payments = %d", resp.Count, len(resp.Payments))
				}
			}
		})
	}
}

func TestPaymentsEmptyUsesCurrentMonthAndEmptyArrays(t *testing.T) {
	h := NewRead(store.NewFake(), store.NewFake(), testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	rec := getPayments(h, "", "Bearer "+testAPIToken)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	want := `{"from":"2026-12-01","to":"2026-12-31","total_cents":0,"count":0,"by_payer":[],"payments":[],` +
		`"unmatched_total_cents":0,"unmatched_count":0,"by_member":[]}`
	if rec.Body.String() != want {
		t.Errorf("body = %s\nwant   %s", rec.Body.String(), want)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

// TestPaymentsGolden pins the JSON contract shared with the app.
// Regenerate with: go test ./pkg/httpapi -run Golden -update
func TestPaymentsGolden(t *testing.T) {
	st := store.NewFake()
	eat := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, payments.EAT) }
	seedPayment(t, st, "RKTQDM7W6S", "JOHN", "DOE", 125050, eat(1, 9, 0))
	seedPayment(t, st, "RKTQDM7W6T", "jane", "", 100000, eat(2, 10, 15))
	seedPayment(t, st, "RKTQDM7W6U", "Jane", "", 50000, eat(3, 18, 30))
	seedPayment(t, st, "RKTQDM7W6V", "", "", 25000, eat(31, 23, 59))
	// Outside the month, must not appear.
	seedPayment(t, st, "RKTQDM7W6X", "OUT", "SIDE", 999, time.Date(2027, 1, 1, 0, 0, 0, 0, payments.EAT))

	h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	rec := getPayments(h, "?from=2026-12-01&to=2026-12-31", "Bearer "+testAPIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body %q)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}

	var got bytes.Buffer
	if err := json.Indent(&got, rec.Body.Bytes(), "", "  "); err != nil {
		t.Fatalf("indent: %v", err)
	}
	got.WriteByte('\n')

	golden := filepath.Join("testdata", "payments_response.golden.json")
	if *update {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("response does not match golden\n got: %s\nwant: %s", got.String(), want)
	}
}

func TestPaymentsStoreTimeout(t *testing.T) {
	h := NewRead(blockingStore{}, store.NewFake(), testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	if h.timeout != storeTimeout {
		t.Fatalf("default timeout = %v, want %v", h.timeout, storeTimeout)
	}
	h.timeout = 20 * time.Millisecond

	rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != readInternalBody {
		t.Fatalf("status %d body %q, want 500 %q", rec.Code, rec.Body.String(), readInternalBody)
	}
}
