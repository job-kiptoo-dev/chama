package members

import (
	"sort"
	"strings"

	"chama/pkg/payments"
)

// MemberTotal is one member's contributions in a range. ExpectedCents and
// BalanceCents are nil when no expectation applies (see BuildLedger).
type MemberTotal struct {
	MemberID      int64
	Name          string
	Archived      bool
	TotalCents    int64
	Count         int
	ExpectedCents *int64
	BalanceCents  *int64
}

// Ledger totals a range of payments per member.
type Ledger struct {
	// ByMember is sorted by lower-cased name, then ID, and is never nil.
	ByMember []MemberTotal
	// UnmatchedCents and UnmatchedCount cover ambiguous and unmatched
	// payments; excluded payments are in neither.
	UnmatchedCents int64
	UnmatchedCount int
}

// BuildLedger totals list per member using asg, the assignments of list in
// the same order. ByMember lists every member not archived at or before
// rng.Start, plus any member with a linked or auto payment in list.
// ExpectedCents is set only when rng is a calendar month, contribution is
// set and the member was not archived before rng.End; BalanceCents is then
// TotalCents minus ExpectedCents. A payment assigned to an ID missing from
// ms, or without an assignment, counts as unmatched.
func BuildLedger(rng payments.Range, list []payments.Payment, asg []Assignment, ms []Member, contribution *int64) Ledger {
	index := make(map[int64]int, len(ms))
	for i, m := range ms {
		index[m.ID] = i
	}
	totals := make(map[int64]*MemberTotal)
	total := func(m Member) *MemberTotal {
		t, ok := totals[m.ID]
		if !ok {
			t = &MemberTotal{MemberID: m.ID, Name: m.Name, Archived: m.ArchivedAt != nil}
			totals[m.ID] = t
		}
		return t
	}
	for _, m := range ms {
		if m.ArchivedAt == nil || m.ArchivedAt.After(rng.Start) {
			total(m)
		}
	}

	var led Ledger
	for i, p := range list {
		a := Assignment{Status: StatusUnmatched}
		if i < len(asg) {
			a = asg[i]
		}
		switch a.Status {
		case StatusExcluded:
			continue
		case StatusLinked, StatusAuto:
			if a.MemberID != nil {
				if mi, ok := index[*a.MemberID]; ok {
					t := total(ms[mi])
					t.TotalCents += p.AmountCents
					t.Count++
					continue
				}
			}
		}
		led.UnmatchedCents += p.AmountCents
		led.UnmatchedCount++
	}

	month := rng.IsCalendarMonth()
	led.ByMember = make([]MemberTotal, 0, len(totals))
	for _, t := range totals {
		m := ms[index[t.MemberID]]
		if month && contribution != nil && (m.ArchivedAt == nil || !m.ArchivedAt.Before(rng.End)) {
			expected := *contribution
			balance := t.TotalCents - expected
			t.ExpectedCents = &expected
			t.BalanceCents = &balance
		}
		led.ByMember = append(led.ByMember, *t)
	}
	sort.Slice(led.ByMember, func(i, j int) bool {
		a, b := led.ByMember[i], led.ByMember[j]
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.MemberID < b.MemberID
	})
	return led
}
