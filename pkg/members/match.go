package members

import (
	"strings"

	"chama/pkg/payments"
)

// Status says how a payment was assigned to a member.
type Status string

// Match statuses.
const (
	// StatusLinked: manually linked to a member.
	StatusLinked Status = "linked"
	// StatusAuto: exactly one eligible member matches the payer name.
	StatusAuto Status = "auto"
	// StatusAmbiguous: two or more eligible members match; none is chosen.
	StatusAmbiguous Status = "ambiguous"
	// StatusUnmatched: no eligible member matches, or the payer has no name.
	StatusUnmatched Status = "unmatched"
	// StatusExcluded: manually marked as not a member payment.
	StatusExcluded Status = "excluded"
)

// minSubsetTokens is the fewest tokens the smaller side of a subset match
// must have, so a lone first name never matches a full name.
const minSubsetTokens = 2

// Assignment is the outcome of matching one payment. MemberID is set only
// for StatusLinked and StatusAuto.
type Assignment struct {
	MemberID *int64
	Status   Status
}

// Matcher matches payments to a fixed member list.
type Matcher struct {
	members []matchMember
}

type matchMember struct {
	m      Member
	tokens []string
}

// NewMatcher precomputes the name tokens of ms.
func NewMatcher(ms []Member) *Matcher {
	mm := make([]matchMember, 0, len(ms))
	for _, m := range ms {
		mm = append(mm, matchMember{m: m, tokens: Tokens(m.Name)})
	}
	return &Matcher{members: mm}
}

// PayerTokens returns the matching tokens of p's raw name parts. PayerName
// is never used, so the "Unknown" placeholder matches nobody.
func PayerTokens(p payments.Payment) []string {
	return Tokens(strings.Join([]string{p.FirstName, p.MiddleName, p.LastName}, " "))
}

// Auto matches p by name alone, ignoring manual links. A member is a
// candidate when its tokens equal the payer's, or one token set is a subset
// of the other and the smaller set has at least two tokens. Only members
// not archived at p.TransTime are eligible. One candidate gives StatusAuto,
// none or an empty payer name StatusUnmatched, more StatusAmbiguous.
func (mt *Matcher) Auto(p payments.Payment) Assignment {
	pt := PayerTokens(p)
	if len(pt) == 0 {
		return Assignment{Status: StatusUnmatched}
	}
	var found *int64
	count := 0
	for _, c := range mt.members {
		if c.m.ArchivedAt != nil && !p.TransTime.Before(*c.m.ArchivedAt) {
			continue
		}
		if !candidate(pt, c.tokens) {
			continue
		}
		count++
		if count > 1 {
			return Assignment{Status: StatusAmbiguous}
		}
		id := c.m.ID
		found = &id
	}
	if count == 0 {
		return Assignment{Status: StatusUnmatched}
	}
	return Assignment{MemberID: found, Status: StatusAuto}
}

// Assign returns one Assignment per payment, in list order. A manual link
// wins over name matching: a link to a member gives StatusLinked (even if
// the member is archived), a link with no member StatusExcluded.
func Assign(list []payments.Payment, ms []Member, links map[string]Link) []Assignment {
	mt := NewMatcher(ms)
	out := make([]Assignment, len(list))
	for i, p := range list {
		if l, ok := links[p.TransID]; ok {
			if l.MemberID == nil {
				out[i] = Assignment{Status: StatusExcluded}
				continue
			}
			id := *l.MemberID
			out[i] = Assignment{MemberID: &id, Status: StatusLinked}
			continue
		}
		out[i] = mt.Auto(p)
	}
	return out
}

func candidate(payer, member []string) bool {
	if len(member) == 0 {
		return false
	}
	switch {
	case equalTokens(payer, member):
		return true
	case len(payer) < len(member):
		return len(payer) >= minSubsetTokens && subset(payer, member)
	case len(member) < len(payer):
		return len(member) >= minSubsetTokens && subset(member, payer)
	}
	return false
}

func equalTokens(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// subset reports whether every token of small is in big. Both are sorted.
func subset(small, big []string) bool {
	j := 0
	for _, s := range small {
		for j < len(big) && big[j] < s {
			j++
		}
		if j == len(big) || big[j] != s {
			return false
		}
		j++
	}
	return true
}
