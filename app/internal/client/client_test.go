package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chama/app/internal/period"
)

const testToken = "test-token-0123456789abcdef0123456789"

// goldenDir holds the server's API contract, shared with the root module.
var goldenDir = filepath.Join("..", "..", "..", "pkg", "httpapi", "testdata")

// goldenPath is the server's read API contract.
var goldenPath = filepath.Join(goldenDir, "payments_response.golden.json")

func readGolden(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}
	return b
}

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	// httptest serves on 127.0.0.1, which NewClient allows over http.
	c, err := NewClient(srv.URL, testToken, srv.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func december(t *testing.T) period.Period {
	t.Helper()
	p, err := period.CustomMonth("2026-12")
	if err != nil {
		t.Fatalf("CustomMonth: %v", err)
	}
	return p
}

// TestContractGolden decodes the server's golden response strictly, so any
// field the server adds or renames fails here, and checks it round-trips.
func TestContractGolden(t *testing.T) {
	golden := readGolden(t)

	dec := json.NewDecoder(bytes.NewReader(golden))
	dec.DisallowUnknownFields()
	var rep Report
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("decode golden strictly: %v", err)
	}

	if rep.From != "2026-12-01" || rep.To != "2026-12-31" || rep.TotalCents != 300050 || rep.Count != 4 {
		t.Errorf("header = %+v", rep)
	}
	if len(rep.ByPayer) != 3 || rep.ByPayer[0] != (PayerTotal{Name: "Jane", TotalCents: 150000, Count: 2}) {
		t.Errorf("by_payer = %+v", rep.ByPayer)
	}
	if len(rep.Payments) != 4 {
		t.Fatalf("payments len = %d", len(rep.Payments))
	}
	p := rep.Payments[3]
	wantTime := time.Date(2026, 12, 1, 9, 0, 0, 0, period.EAT)
	if p.TransID != "RKTQDM7W6S" || p.Name != "John Doe" || p.AmountCents != 125050 ||
		!p.TransTime.Equal(wantTime) || p.ShortCode != "600000" {
		t.Errorf("payment = %+v", p)
	}
	if _, off := p.TransTime.Zone(); off != 3*3600 {
		t.Errorf("offset = %d, want EAT", off)
	}
	if p.Match != MatchUnmatched || p.MemberID != nil || p.MemberName != "" {
		t.Errorf("payment member fields = %+v", p)
	}
	if rep.UnmatchedCount != 4 || rep.UnmatchedTotalCents != 300050 || rep.ByMember == nil || len(rep.ByMember) != 0 {
		t.Errorf("member summary = %d / %d / %+v", rep.UnmatchedTotalCents, rep.UnmatchedCount, rep.ByMember)
	}

	// Re-encoding must reproduce the golden JSON exactly (modulo layout).
	again, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var want, got any
	if err := json.Unmarshal(golden, &want); err != nil {
		t.Fatalf("unmarshal golden: %v", err)
	}
	if err := json.Unmarshal(again, &got); err != nil {
		t.Fatalf("unmarshal again: %v", err)
	}
	wb, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal want: %v", err)
	}
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal got: %v", err)
	}
	if !bytes.Equal(wb, gb) {
		t.Errorf("round trip mismatch:\n got %s\nwant %s", gb, wb)
	}
}

func TestFetchOK(t *testing.T) {
	golden := readGolden(t)
	var gotAuth, gotPath, gotQuery, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(golden); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	defer srv.Close()

	rep, err := newTestClient(t, srv).Fetch(context.Background(), december(t))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/payments" || gotQuery != "month=2026-12" {
		t.Errorf("request = %s %s?%s", gotMethod, gotPath, gotQuery)
	}
	if gotAuth != "Bearer "+testToken {
		t.Errorf("Authorization header = %q", gotAuth)
	}
	if rep.Count != 4 || len(rep.Payments) != 4 {
		t.Errorf("report = %+v", rep)
	}
}

func TestFetchRangeQuery(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if _, err := fmt.Fprint(w, `{"from":"2026-12-01","to":"2026-12-15","total_cents":0,"count":0,"by_payer":[],"payments":[]}`); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	defer srv.Close()

	p, err := period.CustomRange("2026-12-01", "2026-12-15")
	if err != nil {
		t.Fatalf("CustomRange: %v", err)
	}
	if _, err := newTestClient(t, srv).Fetch(context.Background(), p); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotQuery != "from=2026-12-01&to=2026-12-15" {
		t.Errorf("query = %q", gotQuery)
	}
}

func TestFetchErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		check   func(t *testing.T, err error)
		wantMsg string
	}{
		{
			name:   "401",
			status: http.StatusUnauthorized,
			body:   `{"error":"unauthorized"}`,
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrUnauthorized) {
					t.Errorf("err = %v, want ErrUnauthorized", err)
				}
			},
		},
		{
			name:   "422",
			status: http.StatusUnprocessableEntity,
			body:   `{"error":"range too large; narrow the filter"}`,
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrRangeTooLarge) {
					t.Errorf("err = %v, want ErrRangeTooLarge", err)
				}
			},
		},
		{
			name:   "400 carries server message",
			status: http.StatusBadRequest,
			body:   `{"error":"invalid range: month must be YYYY-MM"}`,
			check: func(t *testing.T, err error) {
				if !errors.Is(err, ErrBadRequest) {
					t.Errorf("err = %v, want ErrBadRequest", err)
				}
				var bre *BadRequestError
				if !errors.As(err, &bre) || bre.Message != "invalid range: month must be YYYY-MM" {
					t.Errorf("err = %#v", err)
				}
			},
		},
		{
			name:   "400 without JSON falls back to status text",
			status: http.StatusBadRequest,
			body:   `nope`,
			check: func(t *testing.T, err error) {
				var bre *BadRequestError
				if !errors.As(err, &bre) || bre.Message != "Bad Request" {
					t.Errorf("err = %#v", err)
				}
			},
		},
		{
			name:   "500 is a generic status error",
			status: http.StatusInternalServerError,
			body:   `{"error":"internal error"}`,
			check: func(t *testing.T, err error) {
				var se *StatusError
				if !errors.As(err, &se) || se.Code != 500 || se.Message != "internal error" {
					t.Errorf("err = %#v", err)
				}
				if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrBadRequest) || errors.Is(err, ErrRangeTooLarge) {
					t.Errorf("500 matched a specific sentinel: %v", err)
				}
			},
		},
		{
			name:   "200 with malformed JSON",
			status: http.StatusOK,
			body:   `{"from":`,
			check: func(t *testing.T, err error) {
				if err == nil || !strings.Contains(err.Error(), "decode") {
					t.Errorf("err = %v", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				if _, err := fmt.Fprint(w, tt.body); err != nil {
					t.Errorf("write: %v", err)
				}
			}))
			defer srv.Close()

			_, err := newTestClient(t, srv).Fetch(context.Background(), december(t))
			if err == nil {
				t.Fatal("Fetch returned nil error")
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("error leaks token: %v", err)
			}
			tt.check(t, err)
		})
	}
}

func TestFetchContextCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newTestClient(t, srv).Fetch(ctx, december(t))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestNewClientValidation(t *testing.T) {
	ok := []struct{ in, want string }{
		{"https://chama.example.com", "https://chama.example.com"},
		{"https://chama.example.com/", "https://chama.example.com"},
		{"  https://chama.example.com/base/  ", "https://chama.example.com/base"},
		{"http://localhost:8080", "http://localhost:8080"},
		{"http://127.0.0.1:8080/", "http://127.0.0.1:8080"},
	}
	for _, tt := range ok {
		c, err := NewClient(tt.in, testToken, nil)
		if err != nil {
			t.Errorf("NewClient(%q): %v", tt.in, err)
			continue
		}
		if c.BaseURL != tt.want {
			t.Errorf("NewClient(%q).BaseURL = %q, want %q", tt.in, c.BaseURL, tt.want)
		}
		if c.HTTP == nil || c.HTTP.Timeout != Timeout {
			t.Errorf("NewClient(%q) default HTTP client timeout wrong", tt.in)
		}
	}

	bad := []string{
		"",
		"chama.example.com",
		"http://chama.example.com",
		"http://localhost.evil.com",
		"http://192.168.1.10:8080",
		"ftp://chama.example.com",
		"https://",
		"https://user:pass@chama.example.com",
		"https://chama.example.com/?x=1",
		"https://chama.example.com/#frag",
		"://bad",
	}
	for _, in := range bad {
		if _, err := NewClient(in, testToken, nil); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("NewClient(%q) err = %v, want ErrInvalidConfig", in, err)
		}
	}

	for _, tok := range []string{"", "   ", "has space"} {
		_, err := NewClient("https://chama.example.com", tok, nil)
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("token %q: err = %v, want ErrInvalidConfig", tok, err)
		}
	}
}

func TestClientStringRedactsToken(t *testing.T) {
	c, err := NewClient("https://chama.example.com", testToken, nil)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%v", c), fmt.Sprintf("%s", c)} {
		if strings.Contains(s, testToken) {
			t.Errorf("formatted client leaks token: %s", s)
		}
	}
}

func TestNewestFirst(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, period.EAT)
	rep := Report{Payments: []Payment{
		{TransID: "A", TransTime: t0},
		{TransID: "C", TransTime: t0.Add(time.Hour)},
		{TransID: "B", TransTime: t0},
	}}
	got := rep.NewestFirst()
	ids := []string{got[0].TransID, got[1].TransID, got[2].TransID}
	if strings.Join(ids, ",") != "C,B,A" {
		t.Errorf("order = %v", ids)
	}
	if rep.Payments[0].TransID != "A" {
		t.Error("NewestFirst mutated the report")
	}
}
