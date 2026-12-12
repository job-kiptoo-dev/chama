package members

import (
	"testing"
	"time"

	"chama/pkg/payments"
)

func dec2026() payments.Range {
	return payments.MonthRange(time.Date(2026, 12, 15, 12, 0, 0, 0, payments.EAT))
}

func payAmount(id, first, last string, cents int64, at time.Time) payments.Payment {
	p := pay(id, first, "", last, at)
	p.AmountCents = cents
	return p
}

func findTotal(t *testing.T, led Ledger, id int64) MemberTotal {
	t.Helper()
	for _, mt := range led.ByMember {
		if mt.MemberID == id {
			return mt
		}
	}
	t.Fatalf("member %d not in by_member %+v", id, led.ByMember)
	return MemberTotal{}
}

func hasTotal(led Ledger, id int64) bool {
	for _, mt := range led.ByMember {
		if mt.MemberID == id {
			return true
		}
	}
	return false
}

func TestBuildLedger(t *testing.T) {
	rng := dec2026()
	eat := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 12, 0, 0, 0, payments.EAT) }
	ms := []Member{
		member(1, "jane Kamau"),
		member(2, "Bob Otieno"),                          // no payments, still listed
		archived(member(3, "Mary Achieng"), eat(12, 10)), // archived mid-month
		archived(member(4, "Old Timer"), eat(11, 1)),     // archived before range, no payments
		archived(member(5, "Late Payer"), eat(11, 20)),   // archived before range but linked
		member(6, "Jane Kamau"),                          // same lower name as 1, sorts by id
		archived(member(7, "Edge Case"), rng.Start),      // archived exactly at start: hidden
		archived(member(8, "Ends Later"), rng.End),       // archived exactly at end: expected applies
	}
	list := []payments.Payment{
		payAmount("A1", "BOB", "OTIENO", 1000, eat(12, 1)),
		payAmount("A2", "MARY", "ACHIENG", 2000, eat(12, 5)),
		payAmount("A3", "MARY", "ACHIENG", 4000, eat(12, 11)),
		payAmount("A4", "LATE", "PAYER", 8000, eat(12, 2)),
		payAmount("A5", "JANE", "KAMAU", 16000, eat(12, 3)),
		payAmount("A6", "", "", 32000, eat(12, 4)),
		payAmount("A7", "SOMEONE", "", 64000, eat(12, 6)),
	}
	links := map[string]Link{
		"A4": {TransID: "A4", MemberID: i64(5)},
		"A7": {TransID: "A7"},
	}
	asg := Assign(list, ms, links)
	contribution := int64(5000)
	led := BuildLedger(rng, list, asg, ms, &contribution)

	// A3 (after archive) unmatched, A5 ambiguous (members 1 and 6), A6
	// unmatched, A7 excluded.
	if led.UnmatchedCount != 3 || led.UnmatchedCents != 4000+16000+32000 {
		t.Errorf("unmatched = %d cents / %d, want 52000 / 3", led.UnmatchedCents, led.UnmatchedCount)
	}

	wantOrder := []int64{2, 8, 1, 6, 5, 3}
	if len(led.ByMember) != len(wantOrder) {
		t.Fatalf("by_member = %+v", led.ByMember)
	}
	for i, id := range wantOrder {
		if led.ByMember[i].MemberID != id {
			t.Errorf("by_member[%d] = %d, want %d", i, led.ByMember[i].MemberID, id)
		}
	}
	if hasTotal(led, 4) || hasTotal(led, 7) {
		t.Error("members archived at or before the range start without payments must be hidden")
	}

	bob := findTotal(t, led, 2)
	if bob.TotalCents != 1000 || bob.Count != 1 || bob.Archived {
		t.Errorf("bob = %+v", bob)
	}
	if bob.ExpectedCents == nil || *bob.ExpectedCents != 5000 || bob.BalanceCents == nil || *bob.BalanceCents != -4000 {
		t.Errorf("bob expected/balance = %v/%v", bob.ExpectedCents, bob.BalanceCents)
	}
	mary := findTotal(t, led, 3)
	if mary.TotalCents != 2000 || mary.Count != 1 || !mary.Archived {
		t.Errorf("mary = %+v", mary)
	}
	if mary.ExpectedCents != nil || mary.BalanceCents != nil {
		t.Error("member archived before range end must have no expectation")
	}
	late := findTotal(t, led, 5)
	if late.TotalCents != 8000 || late.Count != 1 || late.ExpectedCents != nil {
		t.Errorf("late = %+v", late)
	}
	jane := findTotal(t, led, 1)
	if jane.TotalCents != 0 || jane.Count != 0 || jane.ExpectedCents == nil || *jane.BalanceCents != -5000 {
		t.Errorf("jane = %+v", jane)
	}
	ends := findTotal(t, led, 8)
	if ends.ExpectedCents == nil || *ends.ExpectedCents != 5000 {
		t.Errorf("member archived exactly at range end must have an expectation: %+v", ends)
	}
}

func TestBuildLedgerExpectationRules(t *testing.T) {
	contribution := int64(5000)
	ms := []Member{member(1, "Jane Kamau")}
	list := []payments.Payment{payAmount("A1", "JANE", "KAMAU", 7000, dec2026().Start)}
	asg := Assign(list, ms, nil)
	partial, err := payments.ParseRange("2026-12-01", "2026-12-15", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name         string
		rng          payments.Range
		contribution *int64
		wantExpected bool
	}{
		{name: "month with contribution", rng: dec2026(), contribution: &contribution, wantExpected: true},
		{name: "month without contribution", rng: dec2026()},
		{name: "partial range", rng: partial, contribution: &contribution},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			led := BuildLedger(tt.rng, list, asg, ms, tt.contribution)
			jane := findTotal(t, led, 1)
			if jane.TotalCents != 7000 {
				t.Fatalf("total = %d", jane.TotalCents)
			}
			if !tt.wantExpected {
				if jane.ExpectedCents != nil || jane.BalanceCents != nil {
					t.Errorf("expected/balance = %v/%v, want nil", jane.ExpectedCents, jane.BalanceCents)
				}
				return
			}
			if jane.ExpectedCents == nil || *jane.ExpectedCents != 5000 || jane.BalanceCents == nil || *jane.BalanceCents != 2000 {
				t.Errorf("expected/balance = %v/%v, want 5000/2000", jane.ExpectedCents, jane.BalanceCents)
			}
		})
	}
	// The contribution value must be copied, not aliased.
	led := BuildLedger(dec2026(), list, asg, ms, &contribution)
	*led.ByMember[0].ExpectedCents = 1
	if contribution != 5000 {
		t.Error("BuildLedger aliases the contribution pointer")
	}
}

func TestBuildLedgerEmptyAndDefensive(t *testing.T) {
	led := BuildLedger(dec2026(), nil, nil, nil, nil)
	if led.ByMember == nil || len(led.ByMember) != 0 || led.UnmatchedCount != 0 {
		t.Fatalf("empty ledger = %+v", led)
	}

	list := []payments.Payment{
		payAmount("A1", "JANE", "KAMAU", 100, dec2026().Start),
		payAmount("A2", "JANE", "KAMAU", 200, dec2026().Start),
	}
	// A link to an unknown member and a missing assignment both count as
	// unmatched.
	asg := []Assignment{{MemberID: i64(42), Status: StatusLinked}}
	led = BuildLedger(dec2026(), list, asg, nil, nil)
	if led.UnmatchedCount != 2 || led.UnmatchedCents != 300 || len(led.ByMember) != 0 {
		t.Fatalf("ledger = %+v", led)
	}
}
