package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
	"chama/pkg/store"
)

func ptrTo[T any](v T) *T { return &v }

// seedChama creates the chama and members in st, returning members by name
// (the second of two same-named members gets a "#2" suffix in the map).
func seedChama(t *testing.T, st *store.Fake, contribution *int64, names ...string) map[string]members.Member {
	t.Helper()
	ctx := context.Background()
	ch, _, err := st.UpsertChama(ctx, "Test Chama", contribution, "600000")
	if err != nil {
		t.Fatalf("seed chama: %v", err)
	}
	out := make(map[string]members.Member, len(names))
	for _, n := range names {
		m, err := st.CreateMember(ctx, ch.ID, n, members.MatchKey(n))
		if err != nil {
			t.Fatalf("seed member: %v", err)
		}
		key := n
		if _, dup := out[key]; dup {
			key += "#2"
		}
		out[key] = m
	}
	return out
}

func archiveMember(t *testing.T, st *store.Fake, m members.Member, at time.Time) {
	t.Helper()
	if _, err := st.UpdateMember(context.Background(), m.ChamaID, m.ID, members.Patch{Archived: ptrTo(true), At: at}); err != nil {
		t.Fatalf("archive: %v", err)
	}
}

func setLink(t *testing.T, st *store.Fake, transID string, memberID *int64) {
	t.Helper()
	if err := st.SetLink(context.Background(), transID, memberID); err != nil {
		t.Fatalf("link %s: %v", transID, err)
	}
}

func decodePayments(t *testing.T, rec interface{ Bytes() []byte }) PaymentsResponse {
	t.Helper()
	var resp PaymentsResponse
	if err := json.Unmarshal(rec.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp
}

func paymentEntry(t *testing.T, resp PaymentsResponse, transID string) PaymentEntryJSON {
	t.Helper()
	for _, p := range resp.Payments {
		if p.TransID == transID {
			return p
		}
	}
	t.Fatalf("payment %s missing", transID)
	return PaymentEntryJSON{}
}

// TestPaymentsWithMembersGolden pins the member fields of the contract.
// Regenerate with: go test ./pkg/httpapi -run Golden -update
func TestPaymentsWithMembersGolden(t *testing.T) {
	st := store.NewFake()
	ms := seedChama(t, st, ptrTo(int64(200000)),
		"Jane Wanjiru Kamau", "John Doe", "Peter Otieno", "Mary Achieng", "Grace Akinyi", "Grace Akinyi")
	eat := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, payments.EAT) }
	archiveMember(t, st, ms["Mary Achieng"], eat(10, 0, 0))

	seedPayment(t, st, "RKTQDM8A01", "JANE", "KAMAU", 100000, eat(1, 8, 0))                               // auto (subset)
	seedPayment(t, st, "RKTQDM8A02", "JOHN", "DOE", 150000, eat(2, 9, 0))                                 // auto
	seedPayment(t, st, "RKTQDM8A03", "GRACE", "AKINYI", 50000, eat(3, 10, 0))                             // ambiguous
	seedPayment(t, st, "RKTQDM8A04", "", "", 25000, eat(4, 11, 0))                                        // unmatched
	seedPayment(t, st, "RKTQDM8A05", "JOHN", "DOE", 200000, eat(5, 12, 0))                                // linked to Peter
	seedPayment(t, st, "RKTQDM8A06", "JANE WANJIRU", "KAMAU", 70000, eat(6, 13, 0))                       // excluded
	seedPayment(t, st, "RKTQDM8A07", "MARY", "ACHIENG", 80000, eat(9, 14, 0))                             // auto, before archive
	seedPayment(t, st, "RKTQDM8A08", "MARY", "ACHIENG", 90000, eat(11, 15, 0))                            // unmatched, after archive
	seedPayment(t, st, "RKTQDM8A09", "OUT", "SIDE", 999, time.Date(2027, 1, 1, 0, 0, 0, 0, payments.EAT)) // outside
	setLink(t, st, "RKTQDM8A05", ptrTo(ms["Peter Otieno"].ID))
	setLink(t, st, "RKTQDM8A06", nil)
	setLink(t, st, "RKTQDM8A09", ptrTo(ms["John Doe"].ID)) // outside the range, must not count

	h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body %q)", rec.Code, rec.Body.String())
	}

	resp := decodePayments(t, rec.Body)
	if resp.UnmatchedCount != 3 || resp.UnmatchedTotalCents != 50000+25000+90000 {
		t.Errorf("unmatched = %d / %d", resp.UnmatchedTotalCents, resp.UnmatchedCount)
	}
	wantMatch := map[string]string{
		"RKTQDM8A01": "auto", "RKTQDM8A02": "auto", "RKTQDM8A03": "ambiguous", "RKTQDM8A04": "unmatched",
		"RKTQDM8A05": "linked", "RKTQDM8A06": "excluded", "RKTQDM8A07": "auto", "RKTQDM8A08": "unmatched",
	}
	for id, want := range wantMatch {
		if got := paymentEntry(t, resp, id).Match; got != want {
			t.Errorf("%s match = %s, want %s", id, got, want)
		}
	}
	if p := paymentEntry(t, resp, "RKTQDM8A05"); p.MemberName != "Peter Otieno" || p.MemberID == nil || *p.MemberID != ms["Peter Otieno"].ID {
		t.Errorf("linked payment = %+v", p)
	}

	var got bytes.Buffer
	if err := json.Indent(&got, rec.Body.Bytes(), "", "  "); err != nil {
		t.Fatalf("indent: %v", err)
	}
	got.WriteByte('\n')
	golden := filepath.Join("testdata", "payments_with_members.golden.json")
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

func TestPaymentsNoChamaAllUnmatched(t *testing.T) {
	st := store.NewFake()
	seedPayment(t, st, "RKTQDM8B01", "JANE", "KAMAU", 1000, time.Date(2026, 12, 2, 9, 0, 0, 0, payments.EAT))
	h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())
	rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	resp := decodePayments(t, rec.Body)
	if resp.ByMember == nil || len(resp.ByMember) != 0 || resp.UnmatchedCount != 1 || resp.UnmatchedTotalCents != 1000 {
		t.Errorf("resp = %+v", resp)
	}
	if !strings.Contains(rec.Body.String(), `"by_member":[]`) {
		t.Errorf("by_member not encoded as []: %s", rec.Body.String())
	}
	if p := resp.Payments[0]; p.Match != "unmatched" || p.MemberID != nil || p.MemberName != "" {
		t.Errorf("payment = %+v", p)
	}
}

func TestPaymentsNonMonthRangeHasNullExpected(t *testing.T) {
	st := store.NewFake()
	seedChama(t, st, ptrTo(int64(200000)), "Jane Kamau")
	seedPayment(t, st, "RKTQDM8C01", "JANE", "KAMAU", 1000, time.Date(2026, 12, 2, 9, 0, 0, 0, payments.EAT))
	h := NewRead(st, st, testAPIToken, func() time.Time { return fixedNow }, quietLogger())

	rec := getPayments(h, "?from=2026-12-01&to=2026-12-15", "Bearer "+testAPIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"expected_cents":null,"balance_cents":null`) {
		t.Errorf("want null expected/balance: %s", rec.Body.String())
	}
	rec = getPayments(h, "?from=2026-12-01&to=2026-12-31", "Bearer "+testAPIToken)
	if !strings.Contains(rec.Body.String(), `"expected_cents":200000,"balance_cents":-199000`) {
		t.Errorf("full-month from/to must have an expectation: %s", rec.Body.String())
	}
}

// failingRegistry fails one Registry method on top of a Fake.
type failingRegistry struct {
	*store.Fake
	failGet, failMembers, failLinks bool
}

var errRegistryDown = errors.New("registry down")

func (f failingRegistry) GetChama(ctx context.Context) (members.Chama, error) {
	if f.failGet {
		return members.Chama{}, errRegistryDown
	}
	return f.Fake.GetChama(ctx)
}

func (f failingRegistry) ListMembers(ctx context.Context, chamaID int64) ([]members.Member, error) {
	if f.failMembers {
		return nil, errRegistryDown
	}
	return f.Fake.ListMembers(ctx, chamaID)
}

func (f failingRegistry) ListLinksRange(ctx context.Context, from, to time.Time) (map[string]members.Link, error) {
	if f.failLinks {
		return nil, errRegistryDown
	}
	return f.Fake.ListLinksRange(ctx, from, to)
}

func TestPaymentsRegistryErrors(t *testing.T) {
	tests := []struct {
		name    string
		reg     func(*store.Fake) store.Registry
		wantLog string
	}{
		{name: "get chama", reg: func(f *store.Fake) store.Registry { return failingRegistry{Fake: f, failGet: true} }, wantLog: "get chama failed"},
		{name: "list members", reg: func(f *store.Fake) store.Registry { return failingRegistry{Fake: f, failMembers: true} }, wantLog: "list members failed"},
		{name: "list links", reg: func(f *store.Fake) store.Registry { return failingRegistry{Fake: f, failLinks: true} }, wantLog: "list links failed"},
		{name: "fake RegistryErr", reg: func(f *store.Fake) store.Registry { f.RegistryErr = errRegistryDown; return f }, wantLog: "get chama failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := store.NewFake()
			seedChama(t, st, nil, "Jane Kamau")
			seedPayment(t, st, "RKTQDM8D01", "JANE", "KAMAU", 1000, time.Date(2026, 12, 2, 9, 0, 0, 0, payments.EAT))
			logs := &bytes.Buffer{}
			h := NewRead(st, tt.reg(st), testAPIToken, func() time.Time { return fixedNow }, slog.New(slog.NewTextHandler(logs, nil)))
			rec := getPayments(h, "?month=2026-12", "Bearer "+testAPIToken)
			if rec.Code != http.StatusInternalServerError || rec.Body.String() != readInternalBody {
				t.Fatalf("got %d %q, want 500 %q", rec.Code, rec.Body.String(), readInternalBody)
			}
			if !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("logs %q missing %q", logs.String(), tt.wantLog)
			}
			if strings.Contains(logs.String(), "Jane") || strings.Contains(logs.String(), "JANE") {
				t.Errorf("logs leak a name: %q", logs.String())
			}
		})
	}
}
