package members

import (
	"testing"
	"time"

	"chama/pkg/payments"
)

var testBase = time.Date(2026, 12, 10, 12, 0, 0, 0, payments.EAT)

func i64(v int64) *int64 { return &v }

func member(id int64, name string) Member {
	return Member{ID: id, ChamaID: 1, Name: name, NameKey: MatchKey(name), CreatedAt: testBase}
}

func archived(m Member, at time.Time) Member {
	m.ArchivedAt = &at
	return m
}

func pay(id, first, middle, last string, at time.Time) payments.Payment {
	name, key := payments.NormalizeName(first, middle, last)
	return payments.Payment{
		TransID: id, AmountCents: 1000, TransTime: at,
		FirstName: first, MiddleName: middle, LastName: last, PayerName: name, PayerKey: key,
	}
}

func assertAssignment(t *testing.T, got Assignment, wantStatus Status, wantID *int64) {
	t.Helper()
	if got.Status != wantStatus {
		t.Fatalf("status = %s, want %s", got.Status, wantStatus)
	}
	switch {
	case wantID == nil && got.MemberID != nil:
		t.Fatalf("member = %d, want none", *got.MemberID)
	case wantID != nil && got.MemberID == nil:
		t.Fatalf("member = none, want %d", *wantID)
	case wantID != nil && *got.MemberID != *wantID:
		t.Fatalf("member = %d, want %d", *got.MemberID, *wantID)
	}
}

func TestMatcherAuto(t *testing.T) {
	tests := []struct {
		name       string
		members    []Member
		payment    payments.Payment
		wantStatus Status
		wantID     *int64
	}{
		{
			name:    "exact match ignores case and order",
			members: []Member{member(1, "Jane Kamau"), member(2, "John Doe")},
			payment: pay("P1", "KAMAU", "", "JANE", testBase), wantStatus: StatusAuto, wantID: i64(1),
		},
		{
			name:    "payer subset of member",
			members: []Member{member(1, "Jane Wanjiru Kamau")},
			payment: pay("P1", "JANE", "", "KAMAU", testBase), wantStatus: StatusAuto, wantID: i64(1),
		},
		{
			name:    "member subset of payer",
			members: []Member{member(1, "Jane Kamau")},
			payment: pay("P1", "JANE", "WANJIRU", "KAMAU", testBase), wantStatus: StatusAuto, wantID: i64(1),
		},
		{
			name:    "single-token payer matches only the single-token member",
			members: []Member{member(1, "Jane Kamau"), member(2, "Jane")},
			payment: pay("P1", "JANE", "", "", testBase), wantStatus: StatusAuto, wantID: i64(2),
		},
		{
			name:    "single-token payer does not match a longer name",
			members: []Member{member(1, "Jane Kamau")},
			payment: pay("P1", "JANE", "", "", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "single-token member does not match a longer payer",
			members: []Member{member(1, "Jane")},
			payment: pay("P1", "JANE", "", "KAMAU", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "same-key members are ambiguous",
			members: []Member{member(1, "Grace Akinyi"), member(2, "AKINYI grace")},
			payment: pay("P1", "GRACE", "", "AKINYI", testBase), wantStatus: StatusAmbiguous,
		},
		{
			name:    "exact plus subset is ambiguous, no tie-break",
			members: []Member{member(1, "Jane Kamau"), member(2, "Jane Wanjiru Kamau")},
			payment: pay("P1", "JANE", "", "KAMAU", testBase), wantStatus: StatusAmbiguous,
		},
		{
			name:    "empty payer name is unmatched even with an Unknown member",
			members: []Member{member(1, "Unknown"), member(2, "Unknown Person")},
			payment: pay("P1", "", "", "", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "initials only payer is unmatched",
			members: []Member{member(1, "Jane Kamau")},
			payment: pay("P1", "J", "", "K", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "no overlap",
			members: []Member{member(1, "Jane Kamau")},
			payment: pay("P1", "PETER", "", "OTIENO", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "partial overlap is not a match",
			members: []Member{member(1, "Jane Kamau")},
			payment: pay("P1", "JANE", "", "OTIENO", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "payment before archive matches",
			members: []Member{archived(member(1, "Mary Achieng"), testBase)},
			payment: pay("P1", "MARY", "", "ACHIENG", testBase.Add(-time.Nanosecond)), wantStatus: StatusAuto, wantID: i64(1),
		},
		{
			name:    "payment at archive time does not match",
			members: []Member{archived(member(1, "Mary Achieng"), testBase)},
			payment: pay("P1", "MARY", "", "ACHIENG", testBase), wantStatus: StatusUnmatched,
		},
		{
			name:    "payment after archive does not match",
			members: []Member{archived(member(1, "Mary Achieng"), testBase)},
			payment: pay("P1", "MARY", "", "ACHIENG", testBase.Add(time.Hour)), wantStatus: StatusUnmatched,
		},
		{
			name:    "archived member does not make an active one ambiguous",
			members: []Member{archived(member(1, "Mary Achieng"), testBase), member(2, "Mary Achieng")},
			payment: pay("P1", "MARY", "", "ACHIENG", testBase.Add(time.Hour)), wantStatus: StatusAuto, wantID: i64(2),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertAssignment(t, NewMatcher(tt.members).Auto(tt.payment), tt.wantStatus, tt.wantID)
		})
	}
}

func TestAssign(t *testing.T) {
	ms := []Member{
		member(1, "Jane Kamau"),
		member(2, "Peter Otieno"),
		archived(member(3, "Mary Achieng"), testBase),
	}
	list := []payments.Payment{
		pay("AUTO0001", "JANE", "", "KAMAU", testBase),
		pay("LINK0001", "JANE", "", "KAMAU", testBase),       // manual link beats auto
		pay("EXCL0001", "JANE", "", "KAMAU", testBase),       // manual null excludes
		pay("ARCH0001", "MARY", "", "ACHIENG", testBase),     // linked to archived member
		pay("NONE0001", "SOMEONE", "", "ELSE", testBase),     // unmatched
		pay("LINK0002", "", "", "", testBase.Add(time.Hour)), // nameless but linked
	}
	links := map[string]Link{
		"LINK0001": {TransID: "LINK0001", MemberID: i64(2)},
		"EXCL0001": {TransID: "EXCL0001"},
		"ARCH0001": {TransID: "ARCH0001", MemberID: i64(3)},
		"LINK0002": {TransID: "LINK0002", MemberID: i64(1)},
		"OTHER001": {TransID: "OTHER001", MemberID: i64(1)}, // not in list
	}
	got := Assign(list, ms, links)
	if len(got) != len(list) {
		t.Fatalf("len = %d, want %d", len(got), len(list))
	}
	want := []struct {
		status Status
		id     *int64
	}{
		{StatusAuto, i64(1)},
		{StatusLinked, i64(2)},
		{StatusExcluded, nil},
		{StatusLinked, i64(3)},
		{StatusUnmatched, nil},
		{StatusLinked, i64(1)},
	}
	for i, w := range want {
		t.Run(list[i].TransID, func(t *testing.T) {
			assertAssignment(t, got[i], w.status, w.id)
		})
	}

	// The returned MemberID must not alias the link map's pointer.
	*got[1].MemberID = 99
	if *links["LINK0001"].MemberID != 2 {
		t.Error("Assign aliases the link's MemberID")
	}
}

func TestAssignEmpty(t *testing.T) {
	if got := Assign(nil, nil, nil); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
