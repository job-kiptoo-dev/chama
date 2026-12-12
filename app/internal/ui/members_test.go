package ui

import (
	"reflect"
	"testing"
	"time"

	"chama/app/internal/client"
)

func i64(v int64) *int64 { return &v }

func TestMemberOptions(t *testing.T) {
	active := []client.Member{
		{ID: 3, Name: "Grace Akinyi"},
		{ID: 5, Name: "grace akinyi"},
		{ID: 1, Name: "Jane Kamau"},
	}
	tests := []struct {
		name       string
		p          client.Payment
		wantLabels []string
		wantCur    string
	}{
		{
			name:       "auto",
			p:          client.Payment{Match: client.MatchAuto, MemberID: i64(1), MemberName: "Jane Kamau"},
			wantLabels: []string{"Grace Akinyi (#3)", "grace akinyi (#5)", "Jane Kamau", optNotMember},
			wantCur:    "Jane Kamau",
		},
		{
			name:       "linked offers automatic matching",
			p:          client.Payment{Match: client.MatchLinked, MemberID: i64(5)},
			wantLabels: []string{"Grace Akinyi (#3)", "grace akinyi (#5)", "Jane Kamau", optNotMember, optAutomatic},
			wantCur:    "grace akinyi (#5)",
		},
		{
			name:       "excluded offers automatic matching",
			p:          client.Payment{Match: client.MatchExcluded},
			wantLabels: []string{"Grace Akinyi (#3)", "grace akinyi (#5)", "Jane Kamau", optNotMember, optAutomatic},
			wantCur:    optNotMember,
		},
		{
			name:       "unmatched",
			p:          client.Payment{Match: client.MatchUnmatched},
			wantLabels: []string{"Grace Akinyi (#3)", "grace akinyi (#5)", "Jane Kamau", optNotMember},
		},
		{
			name:       "linked to archived member preselects nothing",
			p:          client.Payment{Match: client.MatchLinked, MemberID: i64(99)},
			wantLabels: []string{"Grace Akinyi (#3)", "grace akinyi (#5)", "Jane Kamau", optNotMember, optAutomatic},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := memberOptions(active, tt.p)
			if got := optionLabels(opts); !reflect.DeepEqual(got, tt.wantLabels) {
				t.Fatalf("labels = %q, want %q", got, tt.wantLabels)
			}
			if got := currentOption(opts, tt.p); got != tt.wantCur {
				t.Errorf("current = %q, want %q", got, tt.wantCur)
			}
		})
	}

	opts := memberOptions(active, client.Payment{Match: client.MatchLinked})
	if o, ok := findOption(opts, "grace akinyi (#5)"); !ok || o.MemberID == nil || *o.MemberID != 5 || o.Clear {
		t.Errorf("member option = %+v", o)
	}
	if o, ok := findOption(opts, optNotMember); !ok || o.MemberID != nil || o.Clear {
		t.Errorf("not a member option = %+v", o)
	}
	if o, ok := findOption(opts, optAutomatic); !ok || !o.Clear {
		t.Errorf("automatic option = %+v", o)
	}
	if _, ok := findOption(opts, "nope"); ok {
		t.Error("found a missing option")
	}
	if got := memberOptions(nil, client.Payment{}); len(got) != 1 || got[0].Label != optNotMember {
		t.Errorf("no members = %+v", got)
	}
}

func TestActiveMembers(t *testing.T) {
	got := activeMembers([]client.Member{{ID: 1}, {ID: 2, Archived: true}, {ID: 3}})
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Errorf("active = %+v", got)
	}
}

func TestChamaAndMemberText(t *testing.T) {
	if got := chamaHeaderText(client.Chama{Name: "Umoja", MonthlyContributionCents: i64(200000)}); got != "Umoja · KES 2,000.00 / month" {
		t.Errorf("header = %q", got)
	}
	if got := chamaHeaderText(client.Chama{Name: "Umoja"}); got != "Umoja" {
		t.Errorf("header = %q", got)
	}
	if got := contributionText(client.Chama{MonthlyContributionCents: i64(200050)}); got != "2000.50" {
		t.Errorf("contribution = %q", got)
	}
	if got := contributionText(client.Chama{}); got != "" {
		t.Errorf("contribution = %q", got)
	}
	at := time.Date(2026, 12, 9, 22, 0, 0, 0, time.UTC) // 10 Dec in EAT
	if title, detail := memberRowText(client.Member{Name: "Mary", Archived: true, ArchivedAt: &at}); title != "Mary" || detail != "Archived 10 Dec 2026" {
		t.Errorf("archived row = %q %q", title, detail)
	}
	if _, detail := memberRowText(client.Member{Name: "Jane"}); detail != "" {
		t.Errorf("active row detail = %q", detail)
	}
}

func TestMatchLabelAndRowDetail(t *testing.T) {
	base := client.Payment{TransID: "RKTQDM7W6S", Name: "Jane Kamau", AmountCents: 100}
	tests := []struct {
		match, member, want string
	}{
		{client.MatchAuto, "Jane Wanjiru Kamau", "→ Jane Wanjiru Kamau · RKTQDM7W6S"},
		{client.MatchLinked, "Peter Otieno", "✓ Peter Otieno · RKTQDM7W6S"},
		{client.MatchUnmatched, "", "Unmatched · RKTQDM7W6S"},
		{client.MatchAmbiguous, "", "Ambiguous: link manually · RKTQDM7W6S"},
		{client.MatchExcluded, "", "Not a member · RKTQDM7W6S"},
		{"", "", "RKTQDM7W6S"}, // older server
	}
	for _, tt := range tests {
		p := base
		p.Match, p.MemberName = tt.match, tt.member
		if _, _, detail, _ := paymentRowText(p); detail != tt.want {
			t.Errorf("%s: detail = %q, want %q", tt.match, detail, tt.want)
		}
	}
}

func TestMemberTotalRowText(t *testing.T) {
	tests := []struct {
		name                     string
		mt                       client.MemberTotal
		wantName, wantDetail, wx string
	}{
		{
			name:     "behind",
			mt:       client.MemberTotal{Name: "Jane", TotalCents: 150000, Count: 1, ExpectedCents: i64(200000), BalanceCents: i64(-50000)},
			wantName: "Jane", wantDetail: "Expected KES 2,000.00 · Behind KES 500.00", wx: "1 payment",
		},
		{
			name:     "paid",
			mt:       client.MemberTotal{Name: "Jane", TotalCents: 200000, Count: 2, ExpectedCents: i64(200000), BalanceCents: i64(0)},
			wantName: "Jane", wantDetail: "Expected KES 2,000.00 · Paid", wx: "2 payments",
		},
		{
			name:     "ahead",
			mt:       client.MemberTotal{Name: "Jane", TotalCents: 210000, Count: 2, ExpectedCents: i64(200000), BalanceCents: i64(10000)},
			wantName: "Jane", wantDetail: "Expected KES 2,000.00 · Ahead KES 100.00", wx: "2 payments",
		},
		{
			name:     "no expectation, archived",
			mt:       client.MemberTotal{Name: "Mary", Archived: true, TotalCents: 80000, Count: 1},
			wantName: "Mary (archived)", wantDetail: "1 payment",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, total, detail, extra := memberTotalRowText(tt.mt)
			if name != tt.wantName || detail != tt.wantDetail || extra != tt.wx {
				t.Errorf("row = %q %q %q %q", name, total, detail, extra)
			}
		})
	}
	name, total, detail := unmatchedRowText(client.Report{UnmatchedTotalCents: 165000, UnmatchedCount: 3})
	if name != "Unmatched" || total != "KES 1,650.00" || detail != "3 payments" {
		t.Errorf("unmatched row = %q %q %q", name, total, detail)
	}
}
