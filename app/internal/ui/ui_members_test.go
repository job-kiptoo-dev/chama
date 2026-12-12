package ui

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"chama/app/internal/client"
	"chama/app/internal/period"
)

// memberReport has one payment per match status.
func memberReport() client.Report {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, period.EAT)
	pay := func(id, name string, h int, match, member string, mid *int64) client.Payment {
		return client.Payment{
			TransID: id, Name: name, AmountCents: 100000, TransTime: t0.Add(time.Duration(h) * time.Hour),
			ShortCode: "600000", Match: match, MemberName: member, MemberID: mid,
		}
	}
	return client.Report{
		From: "2026-12-01", To: "2026-12-31", TotalCents: 500000, Count: 5,
		ByPayer: []client.PayerTotal{{Name: "Jane Kamau", TotalCents: 500000, Count: 5}},
		Payments: []client.Payment{
			pay("RKTQDM8A01", "Jane Kamau", 1, client.MatchAuto, "Jane Kamau", i64(1)),
			pay("RKTQDM8A02", "John Doe", 2, client.MatchLinked, "Peter Otieno", i64(2)),
			pay("RKTQDM8A03", "Grace Akinyi", 3, client.MatchAmbiguous, "", nil),
			pay("RKTQDM8A04", "Unknown", 4, client.MatchUnmatched, "", nil),
			pay("RKTQDM8A05", "Jane Kamau", 5, client.MatchExcluded, "", nil),
		},
		UnmatchedTotalCents: 200000, UnmatchedCount: 2,
		ByMember: []client.MemberTotal{
			{MemberID: 1, Name: "Jane Kamau", TotalCents: 100000, Count: 1, ExpectedCents: i64(200000), BalanceCents: i64(-100000)},
			{MemberID: 2, Name: "Peter Otieno", TotalCents: 100000, Count: 1},
		},
	}
}

func registryBackend() *fakeBackend {
	return &fakeBackend{
		report: memberReport(),
		chama:  &client.Chama{ID: 1, Name: "Umoja", MonthlyContributionCents: i64(200000)},
		members: []client.Member{
			{ID: 1, Name: "Jane Kamau"},
			{ID: 2, Name: "Peter Otieno"},
			{ID: 3, Name: "Mary Achieng", Archived: true},
		},
	}
}

func overlayShown(tr *Treasurer) bool {
	return tr.win.Canvas().Overlays().Top() != nil
}

func TestTabOrder(t *testing.T) {
	tr, _, _ := setup(t, false, &fakeBackend{})
	var names []string
	for _, it := range tr.tabs.Items {
		names = append(names, it.Text)
	}
	if !reflect.DeepEqual(names, []string{"Payments", "Totals", "Members", "Settings"}) {
		t.Errorf("tabs = %v", names)
	}
}

func TestStartLoadsRegistry(t *testing.T) {
	f := registryBackend()
	tr, _, _ := setup(t, true, f)
	tr.Start()

	mv := tr.members
	if mv.chama == nil || mv.header.Text != "Umoja · KES 2,000.00 / month" {
		t.Fatalf("chama = %+v header = %q", mv.chama, mv.header.Text)
	}
	if len(mv.items) != 2 || mv.list.Length() != 2 {
		t.Errorf("members = %+v", mv.items)
	}
	if !mv.chamaBox.Visible() || mv.setupBox.Visible() {
		t.Error("chama view not shown")
	}
	if !reflect.DeepEqual(f.included, []bool{false}) {
		t.Errorf("includeArchived = %v", f.included)
	}
}

func TestNoChamaShowsSetup(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.Start()

	mv := tr.members
	if mv.chama != nil || !mv.loaded || !mv.setupBox.Visible() || mv.chamaBox.Visible() {
		t.Fatalf("setup state wrong: chama=%v loaded=%v", mv.chama, mv.loaded)
	}
	if mv.setupMessage.Text != "No chama set up yet" {
		t.Errorf("message = %q", mv.setupMessage.Text)
	}
	if f.countCalls("ListMembers") != 0 {
		t.Error("listed members without a chama")
	}
	if tr.tabs.Selected() != tr.paymentsTab {
		t.Errorf("tab = %s, want Payments", tr.tabs.Selected().Text)
	}

	// Tapping a payment without a chama points to the Members tab.
	tr.openLinkDialog(sampleReport().Payments[0])
	if tr.tabs.Selected() != tr.membersTab {
		t.Errorf("tab = %s, want Members", tr.tabs.Selected().Text)
	}
}

func TestSaveChamaSendsCentsThenReloads(t *testing.T) {
	f := &fakeBackend{report: sampleReport()}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())

	cents, err := parseKES("2,000.50")
	if err != nil {
		t.Fatal(err)
	}
	tr.saveChama("  Umoja  ", cents)

	if got := f.calledLog(); !contains(got, `PutChama "Umoja" 200050`) {
		t.Fatalf("calls = %v", got)
	}
	if len(f.calls()) != fetches+1 {
		t.Errorf("payments not refreshed after save")
	}
	if tr.members.chama == nil || tr.members.header.Text != "Umoja · KES 2,000.50 / month" {
		t.Errorf("registry not reloaded: %+v", tr.members.chama)
	}

	tr.saveChama("Umoja", nil)
	if got := f.calledLog(); !contains(got, `PutChama "Umoja" null`) {
		t.Errorf("calls = %v", got)
	}
}

func TestSaveChamaErrorDoesNotReload(t *testing.T) {
	f := &fakeBackend{report: sampleReport(), errs: map[string]error{
		"PutChama": &client.APIError{Status: 400, Code: "invalid_name", Message: "invalid name: must not be empty"},
	}}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())
	tr.saveChama("x", nil)
	if len(f.calls()) != fetches {
		t.Error("refreshed after a failed save")
	}
	if !overlayShown(tr) {
		t.Error("no error dialog")
	}
}

func TestAddMember(t *testing.T) {
	f := registryBackend()
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())

	tr.addMember("  Grace   Akinyi ", false)
	if !contains(f.calledLog(), `CreateMember "Grace Akinyi" false`) {
		t.Fatalf("calls = %v", f.calledLog())
	}
	if len(f.calls()) != fetches+1 || len(tr.members.items) != 3 {
		t.Errorf("not reloaded: fetches=%d members=%d", len(f.calls()), len(tr.members.items))
	}
	if tr.members.status.Text != "Added Grace Akinyi." {
		t.Errorf("status = %q", tr.members.status.Text)
	}
}

func TestAddMemberDuplicateAsksThenAllows(t *testing.T) {
	f := registryBackend()
	f.errs = map[string]error{"CreateMember": &client.APIError{Status: 409, Code: client.CodeDuplicateName, Message: "dup"}}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())

	tr.addMember("Jane Kamau", false)
	if !overlayShown(tr) {
		t.Fatal("no confirmation dialog for a duplicate name")
	}
	if len(f.calls()) != fetches || f.countCalls("CreateMember") != 1 {
		t.Fatalf("duplicate path refreshed or retried: %v", f.calledLog())
	}

	// What the confirmation's "Yes" does.
	tr.addMember("Jane Kamau", true)
	if !contains(f.calledLog(), `CreateMember "Jane Kamau" true`) || len(f.calls()) != fetches+1 {
		t.Errorf("allowed retry not sent or not reloaded: %v", f.calledLog())
	}
}

func TestAddMemberChamaMissingGoesToMembers(t *testing.T) {
	f := &fakeBackend{report: sampleReport(), errs: map[string]error{
		"CreateMember": &client.APIError{Status: 409, Code: client.CodeChamaNotFound, Message: "chama not set up"},
	}}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	tr.addMember("Jane Kamau", false)
	if tr.tabs.Selected() != tr.membersTab {
		t.Errorf("tab = %s, want Members", tr.tabs.Selected().Text)
	}
}

func TestRenameAndArchiveSendPointers(t *testing.T) {
	f := registryBackend()
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())

	tr.renameMember(1, " Jane  Wanjiru Kamau ", false)
	tr.setArchived(2, true)
	tr.setArchived(3, false)
	want := []string{
		`UpdateMember 1 "Jane Wanjiru Kamau" - false`,
		`UpdateMember 2 - true false`,
		`UpdateMember 3 - false false`,
	}
	for _, w := range want {
		if !contains(f.calledLog(), w) {
			t.Errorf("missing call %q in %v", w, f.calledLog())
		}
	}
	if len(f.calls()) != fetches+3 {
		t.Errorf("fetches = %d, want %d", len(f.calls()), fetches+3)
	}
}

func TestRenameDuplicateAsks(t *testing.T) {
	f := registryBackend()
	f.errs = map[string]error{"UpdateMember": &client.APIError{Status: 409, Code: client.CodeDuplicateName, Message: "dup"}}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())
	tr.renameMember(2, "Jane Kamau", false)
	if !overlayShown(tr) || len(f.calls()) != fetches {
		t.Fatal("duplicate rename did not ask")
	}
	tr.renameMember(2, "Jane Kamau", true)
	if !contains(f.calledLog(), `UpdateMember 2 "Jane Kamau" - true`) {
		t.Errorf("calls = %v", f.calledLog())
	}

	// Archive never asks about duplicates; the error is shown.
	f.errs["UpdateMember"] = &client.APIError{Status: 404, Code: "member_not_found", Message: "member not found"}
	before := len(f.calls())
	tr.setArchived(9, true)
	if len(f.calls()) != before {
		t.Error("refreshed after a failed archive")
	}
}

func TestShowArchived(t *testing.T) {
	f := registryBackend()
	tr, _, _ := setup(t, true, f)
	tr.Start()
	tr.members.archivedChk.SetChecked(true)
	if got := f.included; len(got) != 2 || got[1] != true {
		t.Fatalf("includeArchived = %v", got)
	}
	if len(tr.members.items) != 3 {
		t.Errorf("members = %+v", tr.members.items)
	}
	_, detail := memberRowText(tr.members.items[2])
	if !strings.HasPrefix(detail, "Archived") {
		t.Errorf("archived detail = %q", detail)
	}
}

func TestLoadRegistryUnauthorized(t *testing.T) {
	f := registryBackend()
	f.errs = map[string]error{"GetChama": client.ErrUnauthorized}
	tr, _, _ := setup(t, true, f)
	tr.loadRegistry()
	if tr.tabs.Selected() != tr.settingsTab {
		t.Errorf("tab = %s, want Settings", tr.tabs.Selected().Text)
	}
	if tr.members.status.Text != "Token rejected" {
		t.Errorf("status = %q", tr.members.status.Text)
	}
}

func TestLoadRegistryStaleDropped(t *testing.T) {
	tr, _, _ := setup(t, true, registryBackend())
	tr.members.seq = 3
	tr.applyRegistry(2, &client.Chama{Name: "Old"}, nil, nil)
	if tr.members.loaded || tr.members.chama != nil {
		t.Error("stale registry result applied")
	}
}

func TestApplyLink(t *testing.T) {
	tests := []struct {
		name string
		opt  linkOption
		want string
	}{
		{"member", linkOption{Label: "Peter Otieno", MemberID: i64(2)}, `SetLink "RKTQDM8A01" 2`},
		{"not a member", linkOption{Label: optNotMember}, `SetLink "RKTQDM8A01" null`},
		{"automatic", linkOption{Label: optAutomatic, Clear: true}, `ClearLink "RKTQDM8A01"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := registryBackend()
			tr, _, _ := setup(t, true, f)
			tr.Start()
			fetches := len(f.calls())
			tr.applyLink("RKTQDM8A01", tt.opt)
			if !contains(f.calledLog(), tt.want) {
				t.Fatalf("calls = %v, want %q", f.calledLog(), tt.want)
			}
			if len(f.calls()) != fetches+1 {
				t.Errorf("not refreshed after link")
			}
		})
	}
}

func TestApplyLinkErrorDoesNotRefresh(t *testing.T) {
	f := registryBackend()
	f.errs = map[string]error{"SetLink": &client.APIError{Status: 422, Code: "invalid_member", Message: "member does not exist"}}
	tr, _, _ := setup(t, true, f)
	tr.Start()
	fetches := len(f.calls())
	tr.applyLink("RKTQDM8A01", linkOption{MemberID: i64(9)})
	if len(f.calls()) != fetches {
		t.Error("refreshed after a failed link")
	}
	if tr.status.Text != "Not saved" || !overlayShown(tr) {
		t.Errorf("status = %q overlay=%v", tr.status.Text, overlayShown(tr))
	}
}

func TestOpenLinkDialogShowsDialog(t *testing.T) {
	tr, _, _ := setup(t, true, registryBackend())
	tr.Start()
	tr.openLinkDialog(tr.rows[0])
	if !overlayShown(tr) {
		t.Error("link dialog not shown")
	}
}

func TestFilterNeedsAttention(t *testing.T) {
	tr, _, _ := setup(t, true, registryBackend())
	tr.Start()
	if tr.paymentsList.Length() != 5 {
		t.Fatalf("rows = %d", tr.paymentsList.Length())
	}
	tr.filterSelect.SetSelected(optNeedsAttention)
	if tr.paymentsList.Length() != 2 {
		t.Fatalf("filtered rows = %d, want 2", tr.paymentsList.Length())
	}
	for _, p := range tr.rows {
		if !needsAttention(p) {
			t.Errorf("row %s (%s) does not need attention", p.TransID, p.Match)
		}
	}
	// The filter survives a refresh.
	tr.refresh()
	if tr.paymentsList.Length() != 2 {
		t.Errorf("filter lost on refresh: %d rows", tr.paymentsList.Length())
	}
	tr.filterSelect.SetSelected(optAllPayments)
	if tr.paymentsList.Length() != 5 {
		t.Errorf("rows = %d after clearing filter", tr.paymentsList.Length())
	}
}

func TestFilterNothingNeedsAttention(t *testing.T) {
	tr, _, _ := setup(t, true, &fakeBackend{report: sampleReport()})
	tr.Start()
	tr.filterSelect.SetSelected(optNeedsAttention)
	if tr.paymentsList.Length() != 0 || tr.status.Text != "No payments need attention." {
		t.Errorf("rows = %d status = %q", tr.paymentsList.Length(), tr.status.Text)
	}
}

func TestSummaryShowsUnmatched(t *testing.T) {
	tr, _, _ := setup(t, true, registryBackend())
	tr.Start()
	if got := tr.summary.Text; got != "Total KES 5,000.00 · 5 payments · Unmatched KES 2,000.00 (2)" {
		t.Errorf("summary = %q", got)
	}
}

func TestTotalsByMemberDefaultAndSwitch(t *testing.T) {
	tr, _, _ := setup(t, true, registryBackend())
	tr.Start()
	if tr.totalsMode != optByMember || tr.totalsSelect.Selected != optByMember {
		t.Fatalf("mode = %q, want By member", tr.totalsMode)
	}
	if tr.totalsList.Length() != 3 {
		t.Fatalf("rows = %+v", tr.totalRows)
	}
	if r := tr.totalRows[0]; r.title != "Unmatched" || r.value != "KES 2,000.00" || r.detail != "2 payments" {
		t.Errorf("unmatched row = %+v", r)
	}
	if r := tr.totalRows[1]; r.title != "Jane Kamau" || r.detail != "Expected KES 2,000.00 · Behind KES 1,000.00" || r.extra != "1 payment" {
		t.Errorf("jane row = %+v", r)
	}
	if r := tr.totalRows[2]; r.detail != "1 payment" || r.extra != "" {
		t.Errorf("peter row = %+v", r)
	}

	tr.totalsSelect.SetSelected(optByPayer)
	if tr.totalsList.Length() != 1 || tr.totalRows[0].title != "Jane Kamau" || tr.totalRows[0].detail != "5 payments" {
		t.Errorf("payer rows = %+v", tr.totalRows)
	}
	// The user's choice is kept across refreshes.
	tr.refresh()
	if tr.totalsMode != optByPayer {
		t.Errorf("mode reset to %q on refresh", tr.totalsMode)
	}
}

func TestTotalsDefaultByPayerWithoutMembers(t *testing.T) {
	tr, _, _ := setup(t, true, &fakeBackend{report: sampleReport()})
	tr.Start()
	if tr.totalsMode != optByPayer || tr.totalsSelect.Selected != optByPayer || tr.totalsList.Length() != 2 {
		t.Errorf("mode = %q rows = %d", tr.totalsMode, tr.totalsList.Length())
	}
}

func TestFriendlyErrorRegistry(t *testing.T) {
	f := friendlyError(&client.APIError{Status: 409, Code: client.CodeChamaNotFound, Message: "chama not set up"})
	if f.title != "Set up the chama first" || !f.toMembers || f.toSettings {
		t.Errorf("chama not found = %+v", f)
	}
	f = friendlyError(&client.APIError{Status: 422, Code: "member_limit", Message: "at most 1000 members"})
	if f.title != "Not saved" || f.message != "at most 1000 members" || f.toMembers {
		t.Errorf("api error = %+v", f)
	}
	if f := friendlyError(errors.Join(errors.New("x"), client.ErrUnauthorized)); !f.toSettings {
		t.Errorf("wrapped unauthorized = %+v", f)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
