package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"chama/app/internal/client"
	"chama/app/internal/period"
)

const (
	testBaseURL = "https://chama.example.com"
	testToken   = "test-token-0123456789abcdef0123456789"
)

// fakeBackend records calls and returns configurable results. Errors in
// errs are keyed by method name; err applies to Fetch.
type fakeBackend struct {
	mu      sync.Mutex
	report  client.Report
	err     error
	periods []period.Period

	chama    *client.Chama // nil: GetChama fails with chama_not_found
	members  []client.Member
	errs     map[string]error
	log      []string // registry calls, e.g. "SetLink RKTQDM7W6S 7"
	included []bool   // includeArchived per ListMembers call
}

func (f *fakeBackend) Fetch(_ context.Context, p period.Period) (client.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.periods = append(f.periods, p)
	return f.report, f.err
}

func (f *fakeBackend) calls() []period.Period {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]period.Period(nil), f.periods...)
}

// record logs a registry call and returns its configured error.
func (f *fakeBackend) record(method string, args ...any) error {
	entry := method
	for _, a := range args {
		entry += " " + fmtArg(a)
	}
	f.log = append(f.log, entry)
	return f.errs[method]
}

func fmtArg(a any) string {
	switch v := a.(type) {
	case *int64:
		if v == nil {
			return "null"
		}
		return strconv.FormatInt(*v, 10)
	case *string:
		if v == nil {
			return "-"
		}
		return strconv.Quote(*v)
	case *bool:
		if v == nil {
			return "-"
		}
		return strconv.FormatBool(*v)
	case string:
		return strconv.Quote(v)
	default:
		return fmt.Sprint(v)
	}
}

func (f *fakeBackend) calledLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

// countCalls returns how many registry calls start with prefix.
func (f *fakeBackend) countCalls(prefix string) int {
	n := 0
	for _, c := range f.calledLog() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeBackend) GetChama(context.Context) (client.Chama, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("GetChama"); err != nil {
		return client.Chama{}, err
	}
	if f.chama == nil {
		return client.Chama{}, &client.APIError{Status: 404, Code: client.CodeChamaNotFound, Message: "chama not set up"}
	}
	return *f.chama, nil
}

func (f *fakeBackend) PutChama(_ context.Context, name string, cents *int64) (client.Chama, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("PutChama", name, cents); err != nil {
		return client.Chama{}, err
	}
	f.chama = &client.Chama{ID: 1, Name: name, ShortCode: "600000", MonthlyContributionCents: cents}
	return *f.chama, nil
}

func (f *fakeBackend) ListMembers(_ context.Context, includeArchived bool) ([]client.Member, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.included = append(f.included, includeArchived)
	if err := f.record("ListMembers", includeArchived); err != nil {
		return nil, err
	}
	out := make([]client.Member, 0, len(f.members))
	for _, m := range f.members {
		if includeArchived || !m.Archived {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeBackend) CreateMember(_ context.Context, name string, allowDup bool) (client.Member, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// A configured duplicate_name error stops applying once duplicates
	// are allowed, like the server.
	if err := f.record("CreateMember", name, allowDup); err != nil && !(allowDup && isDuplicateName(err)) {
		return client.Member{}, err
	}
	m := client.Member{ID: int64(len(f.members) + 1), Name: name}
	f.members = append(f.members, m)
	return m, nil
}

func (f *fakeBackend) UpdateMember(_ context.Context, id int64, name *string, archived *bool, allowDup bool) (client.Member, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("UpdateMember", id, name, archived, allowDup); err != nil && !(allowDup && isDuplicateName(err)) {
		return client.Member{}, err
	}
	for i := range f.members {
		if f.members[i].ID == id {
			if name != nil {
				f.members[i].Name = *name
			}
			if archived != nil {
				f.members[i].Archived = *archived
			}
			return f.members[i], nil
		}
	}
	return client.Member{}, &client.APIError{Status: 404, Code: "member_not_found", Message: "member not found"}
}

func (f *fakeBackend) SetLink(_ context.Context, transID string, memberID *int64) (client.LinkResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.record("SetLink", transID, memberID); err != nil {
		return client.LinkResult{}, err
	}
	return client.LinkResult{TransID: transID, MemberID: memberID, Match: client.MatchLinked}, nil
}

func (f *fakeBackend) ClearLink(_ context.Context, transID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.record("ClearLink", transID)
}

func sampleReport() client.Report {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, period.EAT)
	return client.Report{
		From: "2026-12-01", To: "2026-12-31", TotalCents: 175050, Count: 2,
		ByPayer: []client.PayerTotal{
			{Name: "John Doe", TotalCents: 125050, Count: 1},
			{Name: "Jane", TotalCents: 50000, Count: 1},
		},
		Payments: []client.Payment{
			{TransID: "RKTQDM7W6S", Name: "John Doe", AmountCents: 125050, TransTime: t0, ShortCode: "600000"},
			{TransID: "RKTQDM7W6U", Name: "Jane", AmountCents: 50000, TransTime: t0.Add(50 * time.Hour), ShortCode: "600000"},
		},
	}
}

var testNow = time.Date(2026, 12, 11, 10, 0, 0, 0, period.EAT)

// setup builds a Treasurer on a headless test app with synchronous async.
func setup(t *testing.T, configured bool, f *fakeBackend) (*Treasurer, fyne.App, *[]string) {
	t.Helper()
	a := test.NewTempApp(t)
	if configured {
		a.Preferences().SetString(prefBaseURL, testBaseURL)
		a.Preferences().SetString(prefToken, testToken)
	}
	var factoryCalls []string
	opts := Options{
		NewBackend: func(baseURL, token string) (Backend, error) {
			factoryCalls = append(factoryCalls, baseURL)
			if token != testToken {
				return nil, client.ErrInvalidConfig
			}
			return f, nil
		},
		Now:   func() time.Time { return testNow },
		Async: func(fn func()) { fn() },
	}
	w := test.NewTempWindow(t, nil)
	tr := New(a, w, opts)
	w.SetContent(tr.Content())
	w.Resize(fyne.NewSize(420, 760))
	return tr, a, &factoryCalls
}

func TestStartUnconfiguredOpensSettings(t *testing.T) {
	f := &fakeBackend{}
	tr, _, factoryCalls := setup(t, false, f)
	tr.Start()

	if tr.tabs.Selected() != tr.settingsTab {
		t.Errorf("selected tab = %v, want Settings", tr.tabs.Selected().Text)
	}
	if len(*factoryCalls) != 0 || len(f.calls()) != 0 {
		t.Errorf("fetch attempted without settings")
	}
	if tr.baseURLEntry.Text != DefaultBaseURL {
		t.Errorf("base URL entry = %q, want default", tr.baseURLEntry.Text)
	}
	if !tr.tokenEntry.Password {
		t.Error("token entry is not a password entry")
	}
}

func TestStartFetchesAndRenders(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.Start()

	calls := f.calls()
	if len(calls) != 1 || calls[0].Kind != period.KindThisMonth || calls[0].FromDate() != "2026-12-01" {
		t.Fatalf("fetch calls = %+v", calls)
	}
	if tr.tabs.Selected() != tr.paymentsTab {
		t.Errorf("selected tab = %s", tr.tabs.Selected().Text)
	}
	if got := tr.summary.Text; got != "Total KES 1,750.50 · 2 payments" {
		t.Errorf("summary = %q", got)
	}
	if got := tr.periodLabel.Text; got != "This month (December 2026)" {
		t.Errorf("period label = %q", got)
	}
	if tr.paymentsList.Length() != 2 || tr.rows[0].TransID != "RKTQDM7W6U" {
		t.Errorf("rows not newest first: %+v", tr.rows)
	}
	if tr.totalsList.Length() != 2 {
		t.Errorf("totals length = %d", tr.totalsList.Length())
	}

	// Rendered rows show the formatted values.
	row := newTwoLineRow()
	name, amount, code, date := paymentRowText(tr.rows[0])
	row.set(name, amount, code, date)
	if row.value.Text != "KES 500.00" || row.extra.Text != "03 Dec 2026 11:00" || row.detail.Text != "RKTQDM7W6U" {
		t.Errorf("row = %q %q %q %q", row.title.Text, row.value.Text, row.detail.Text, row.extra.Text)
	}
}

func TestFilterChangeRefetches(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.Start()

	tr.periodSelect.SetSelected(optLastMonth)
	calls := f.calls()
	if len(calls) != 2 || calls[1].Kind != period.KindLastMonth || calls[1].FromDate() != "2026-11-01" {
		t.Fatalf("fetch calls = %+v", calls)
	}

	// Applying a custom range refetches with that range.
	p, err := period.CustomRange("2026-12-01", "2026-12-05")
	if err != nil {
		t.Fatal(err)
	}
	tr.applyCustom(optCustomRange, p)
	calls = f.calls()
	if len(calls) != 3 || calls[2].Values().Encode() != "from=2026-12-01&to=2026-12-05" {
		t.Fatalf("fetch calls = %+v", calls)
	}

	// Reverting the selector does not trigger another fetch.
	tr.choice = optThisMonth
	tr.revertSelect()
	if len(f.calls()) != 3 {
		t.Errorf("revert triggered a fetch")
	}
}

func TestUnauthorizedSwitchesToSettings(t *testing.T) {
	f := &fakeBackend{err: client.ErrUnauthorized}
	tr, _, _ := setup(t, true, f)
	tr.Start()

	if tr.tabs.Selected() != tr.settingsTab {
		t.Errorf("selected tab = %s, want Settings", tr.tabs.Selected().Text)
	}
	if tr.haveData {
		t.Error("haveData set after error")
	}
	if !strings.Contains(tr.status.Text, "Token rejected") {
		t.Errorf("status = %q", tr.status.Text)
	}
}

func TestFailedFetchClearsPreviousPeriod(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	if !tr.haveData || tr.paymentsList.Length() != 2 {
		t.Fatalf("first fetch not applied: haveData=%v rows=%d", tr.haveData, tr.paymentsList.Length())
	}

	f.mu.Lock()
	f.report, f.err = client.Report{}, errors.New("dial tcp: no route")
	f.mu.Unlock()
	tr.periodSelect.SetSelected(optLastMonth)

	if want := period.LastMonth(testNow).Label(); tr.periodLabel.Text != want {
		t.Errorf("period label = %q, want %q", tr.periodLabel.Text, want)
	}
	if tr.haveData {
		t.Error("haveData still set after failed fetch; Export would use the old report")
	}
	if tr.report.Count != 0 || len(tr.report.Payments) != 0 || len(tr.report.ByPayer) != 0 || tr.rows != nil {
		t.Errorf("old report kept: report=%+v rows=%+v", tr.report, tr.rows)
	}
	if tr.paymentsList.Length() != 0 || tr.totalsList.Length() != 0 {
		t.Errorf("lists not cleared: payments=%d totals=%d", tr.paymentsList.Length(), tr.totalsList.Length())
	}
	if tr.summary.Text != "" || tr.totalsHeader.Text != "" {
		t.Errorf("summary = %q, totals header = %q, want empty", tr.summary.Text, tr.totalsHeader.Text)
	}
	if tr.status.Text != "Could not load payments" {
		t.Errorf("status = %q", tr.status.Text)
	}
	tr.export() // must take the "Nothing to export" path, not open a file dialog
}

func TestRangeTooLargeStaysOnPayments(t *testing.T) {
	f := &fakeBackend{err: client.ErrRangeTooLarge}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	if tr.tabs.Selected() != tr.paymentsTab {
		t.Errorf("selected tab = %s, want Payments", tr.tabs.Selected().Text)
	}
}

func TestStaleResultDropped(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.seq = 5
	tr.applyResult(4, sampleReport(), nil)
	if tr.haveData {
		t.Error("stale result was applied")
	}
}

func TestSaveSettingsPersistsAndFetches(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, a, _ := setup(t, false, f)

	tr.baseURLEntry.SetText("  " + testBaseURL + "  ")
	tr.tokenEntry.SetText(testToken)
	tr.saveSettings()

	if got := a.Preferences().String(prefBaseURL); got != testBaseURL {
		t.Errorf("saved base URL = %q", got)
	}
	if got := a.Preferences().String(prefToken); got != testToken {
		t.Error("token not saved")
	}
	if len(f.calls()) != 1 || !tr.haveData {
		t.Errorf("save did not fetch")
	}
	if tr.tabs.Selected() != tr.paymentsTab {
		t.Errorf("selected tab = %s", tr.tabs.Selected().Text)
	}
}

func TestSaveWithPrefilledDefaultServer(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, a, _ := setup(t, false, f)
	if tr.baseURLEntry.Text != DefaultBaseURL {
		t.Fatalf("base URL entry = %q, want %q", tr.baseURLEntry.Text, DefaultBaseURL)
	}

	tr.tokenEntry.SetText(testToken)
	tr.saveSettings()

	if got := a.Preferences().String(prefBaseURL); got != DefaultBaseURL {
		t.Errorf("saved base URL = %q, want %q", got, DefaultBaseURL)
	}
	if len(f.calls()) != 1 {
		t.Errorf("fetch calls = %d, want 1", len(f.calls()))
	}
	if tr.tabs.Selected() != tr.paymentsTab {
		t.Errorf("selected tab = %s, want Payments", tr.tabs.Selected().Text)
	}
}

func TestLegacyPlaceholderIsUnconfigured(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, a, factoryCalls := setup(t, false, f)
	a.Preferences().SetString(prefBaseURL, legacyPlaceholderBaseURL)
	a.Preferences().SetString(prefToken, testToken)
	tr.Start()

	if tr.tabs.Selected() != tr.settingsTab {
		t.Errorf("selected tab = %s, want Settings", tr.tabs.Selected().Text)
	}
	if len(*factoryCalls) != 0 || len(f.calls()) != 0 {
		t.Errorf("factory calls = %v, fetch calls = %d, want none", *factoryCalls, len(f.calls()))
	}
}

func TestSaveSettingsRejectsInvalid(t *testing.T) {
	f := &fakeBackend{}
	tr, a, _ := setup(t, false, f)
	tr.baseURLEntry.SetText(testBaseURL)
	tr.tokenEntry.SetText("wrong")
	tr.saveSettings()
	if a.Preferences().String(prefToken) != "" {
		t.Error("invalid settings were saved")
	}
	if len(f.calls()) != 0 {
		t.Error("fetched with invalid settings")
	}
}

func TestTestConnectionDoesNotSave(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, a, _ := setup(t, false, f)
	tr.baseURLEntry.SetText(testBaseURL)
	tr.tokenEntry.SetText(testToken)
	tr.testConnection()
	if len(f.calls()) != 1 {
		t.Errorf("test connection calls = %d", len(f.calls()))
	}
	if a.Preferences().String(prefToken) != "" {
		t.Error("test connection saved the token")
	}
}

type fakeWriteCloser struct {
	strings.Builder
	closeErr error
	closed   bool
}

func (f *fakeWriteCloser) Close() error {
	f.closed = true
	return f.closeErr
}

func TestWriteAndClose(t *testing.T) {
	w := &fakeWriteCloser{}
	if err := writeAndClose(w, sampleReport()); err != nil {
		t.Fatalf("writeAndClose: %v", err)
	}
	if !w.closed || !strings.HasPrefix(w.String(), "trans_id,date,name,amount_kes,short_code\n") {
		t.Errorf("closed=%v output=%q", w.closed, w.String())
	}

	w = &fakeWriteCloser{closeErr: errors.New("sd card removed")}
	err := writeAndClose(w, sampleReport())
	if err == nil || !strings.Contains(err.Error(), "sd card removed") {
		t.Errorf("err = %v, want close error", err)
	}
}

func TestExportWithoutDataDoesNothing(t *testing.T) {
	tr, _, _ := setup(t, false, &fakeBackend{})
	tr.export() // must show an info dialog, not a file dialog, and not panic
	if tr.haveData {
		t.Error("unexpected data")
	}
}

func TestFriendlyError(t *testing.T) {
	tests := []struct {
		err        error
		title      string
		toSettings bool
	}{
		{errNotConfigured, "Settings needed", true},
		{client.ErrInvalidConfig, "Check settings", true},
		{client.ErrUnauthorized, "Token rejected", true},
		{client.ErrRangeTooLarge, "Too many payments", false},
		{&client.BadRequestError{Message: "month must be YYYY-MM"}, "Filter not accepted", false},
		{&client.StatusError{Code: 500, Message: "internal error"}, "Server problem", false},
		{context.DeadlineExceeded, "Timed out", false},
		{errors.New("dial tcp: no route"), "Could not load payments", false},
	}
	for _, tt := range tests {
		got := friendlyError(tt.err)
		if got.title != tt.title || got.toSettings != tt.toSettings || got.message == "" {
			t.Errorf("friendlyError(%v) = %+v", tt.err, got)
		}
	}
}

func TestSummaryAndRowText(t *testing.T) {
	if got := summaryText(client.Report{TotalCents: 100, Count: 1}); got != "Total KES 1.00 · 1 payment" {
		t.Errorf("summary = %q", got)
	}
	if got := summaryText(client.Report{}); got != "Total KES 0.00 · 0 payments" {
		t.Errorf("summary = %q", got)
	}
	// UTC times are shown in EAT.
	p := client.Payment{Name: "Jane", AmountCents: 123450, TransID: "X", TransTime: time.Date(2026, 1, 2, 21, 30, 0, 0, time.UTC)}
	name, amount, code, date := paymentRowText(p)
	if name != "Jane" || amount != "KES 1,234.50" || code != "X" || date != "03 Jan 2026 00:30" {
		t.Errorf("row = %q %q %q %q", name, amount, code, date)
	}
	n, total, count := payerRowText(client.PayerTotal{Name: "Jane", TotalCents: 50000, Count: 3})
	if n != "Jane" || total != "KES 500.00" || count != "3 payments" {
		t.Errorf("payer row = %q %q %q", n, total, count)
	}
}
