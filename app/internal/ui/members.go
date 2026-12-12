package ui

import (
	"strconv"
	"strings"

	"chama/app/internal/client"
	"chama/app/internal/money"
	"chama/app/internal/period"
)

// Link dialog choices that are not a member.
const (
	optNotMember = "Not a member"
	optAutomatic = "Use automatic matching"
)

// linkOption is one choice in the link dialog. Clear removes the manual
// link; otherwise MemberID (nil = not a member) is sent with SetLink.
type linkOption struct {
	Label    string
	MemberID *int64
	Clear    bool
}

// activeMembers returns the members that are not archived.
func activeMembers(ms []client.Member) []client.Member {
	out := make([]client.Member, 0, len(ms))
	for _, m := range ms {
		if !m.Archived {
			out = append(out, m)
		}
	}
	return out
}

// memberOptions lists the link dialog choices for payment p: one per
// active member (shared names disambiguated as "Name (#id)"), then "Not a
// member", then "Use automatic matching" when p has a manual link.
func memberOptions(active []client.Member, p client.Payment) []linkOption {
	count := make(map[string]int, len(active))
	for _, m := range active {
		count[strings.ToLower(m.Name)]++
	}
	out := make([]linkOption, 0, len(active)+2)
	for _, m := range active {
		label := m.Name
		if count[strings.ToLower(m.Name)] > 1 {
			label += " (#" + strconv.FormatInt(m.ID, 10) + ")"
		}
		id := m.ID
		out = append(out, linkOption{Label: label, MemberID: &id})
	}
	out = append(out, linkOption{Label: optNotMember})
	if p.Match == client.MatchLinked || p.Match == client.MatchExcluded {
		out = append(out, linkOption{Label: optAutomatic, Clear: true})
	}
	return out
}

// currentOption returns the label to preselect for p, or "".
func currentOption(opts []linkOption, p client.Payment) string {
	switch p.Match {
	case client.MatchExcluded:
		return optNotMember
	case client.MatchLinked, client.MatchAuto:
		if p.MemberID == nil {
			return ""
		}
		for _, o := range opts {
			if o.MemberID != nil && *o.MemberID == *p.MemberID {
				return o.Label
			}
		}
	}
	return ""
}

func optionLabels(opts []linkOption) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Label
	}
	return out
}

func findOption(opts []linkOption, label string) (linkOption, bool) {
	for _, o := range opts {
		if o.Label == label {
			return o, true
		}
	}
	return linkOption{}, false
}

// chamaHeaderText is "Name · KES 2,000.00 / month", or just the name when
// no contribution is set.
func chamaHeaderText(ch client.Chama) string {
	if ch.MonthlyContributionCents == nil {
		return ch.Name
	}
	return ch.Name + " · " + money.FormatKES(*ch.MonthlyContributionCents) + " / month"
}

// contributionText pre-fills the contribution entry ("" when unset).
func contributionText(ch client.Chama) string {
	if ch.MonthlyContributionCents == nil {
		return ""
	}
	return money.Decimal(*ch.MonthlyContributionCents)
}

// memberRowText returns the title and detail of a member row.
func memberRowText(m client.Member) (title, detail string) {
	if !m.Archived {
		return m.Name, ""
	}
	if m.ArchivedAt == nil {
		return m.Name, "Archived"
	}
	return m.Name, "Archived " + m.ArchivedAt.In(period.EAT).Format("02 Jan 2006")
}
