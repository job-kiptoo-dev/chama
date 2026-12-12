package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"chama/app/internal/client"
	"chama/app/internal/money"
	"chama/app/internal/period"
)

// rowDateLayout is how payment times are shown in the list (EAT).
const rowDateLayout = "02 Jan 2006 15:04"

// paymentRowText returns name, amount, detail and date for a row. The
// detail is the match label and the transaction code.
func paymentRowText(p client.Payment) (name, amount, detail, date string) {
	detail = p.TransID
	if label := matchLabel(p); label != "" {
		detail = label + " · " + p.TransID
	}
	return p.Name, money.FormatKES(p.AmountCents), detail, p.TransTime.In(period.EAT).Format(rowDateLayout)
}

// matchLabel describes how a payment was matched to a member. It is "" for
// reports from servers without member matching.
func matchLabel(p client.Payment) string {
	switch p.Match {
	case client.MatchAuto:
		return "→ " + p.MemberName
	case client.MatchLinked:
		return "✓ " + p.MemberName
	case client.MatchUnmatched:
		return "Unmatched"
	case client.MatchAmbiguous:
		return "Ambiguous: link manually"
	case client.MatchExcluded:
		return "Not a member"
	default:
		return ""
	}
}

// needsAttention reports whether a payment is ambiguous or unmatched.
func needsAttention(p client.Payment) bool {
	return p.Match == client.MatchAmbiguous || p.Match == client.MatchUnmatched
}

// payerRowText returns name, total and payment count for a totals row.
func payerRowText(pt client.PayerTotal) (name, total, count string) {
	return pt.Name, money.FormatKES(pt.TotalCents), countText(pt.Count)
}

// summaryText is the header above both lists.
func summaryText(r client.Report) string {
	s := "Total " + money.FormatKES(r.TotalCents) + " · " + countText(r.Count)
	if r.UnmatchedCount > 0 {
		s += " · Unmatched " + money.FormatKES(r.UnmatchedTotalCents) + " (" + strconv.Itoa(r.UnmatchedCount) + ")"
	}
	return s
}

// memberTotalRowText returns name, total, detail and extra for a by-member
// totals row. With an expectation the detail says how the member stands
// and extra holds the payment count; without one the detail is the count.
func memberTotalRowText(mt client.MemberTotal) (name, total, detail, extra string) {
	name = mt.Name
	if mt.Archived {
		name += " (archived)"
	}
	total = money.FormatKES(mt.TotalCents)
	if mt.ExpectedCents == nil {
		return name, total, countText(mt.Count), ""
	}
	balance := mt.TotalCents - *mt.ExpectedCents
	if mt.BalanceCents != nil {
		balance = *mt.BalanceCents
	}
	detail = "Expected " + money.FormatKES(*mt.ExpectedCents) + " · "
	switch {
	case balance < 0:
		detail += "Behind " + money.FormatKES(-balance)
	case balance == 0:
		detail += "Paid"
	default:
		detail += "Ahead " + money.FormatKES(balance)
	}
	return name, total, detail, countText(mt.Count)
}

// unmatchedRowText is the first by-member totals row when some payments
// match no member.
func unmatchedRowText(r client.Report) (name, total, detail string) {
	return "Unmatched", money.FormatKES(r.UnmatchedTotalCents), countText(r.UnmatchedCount)
}

func countText(n int) string {
	if n == 1 {
		return "1 payment"
	}
	return strconv.Itoa(n) + " payments"
}

// friendly maps an error to a dialog title and message, and reports whether
// the user should be sent to Settings or to the Members tab.
type friendly struct {
	title      string
	message    string
	toSettings bool
	toMembers  bool
}

func friendlyError(err error) friendly {
	var bre *client.BadRequestError
	var se *client.StatusError
	var ae *client.APIError
	switch {
	case errors.Is(err, client.ErrChamaNotFound):
		return friendly{title: "Set up the chama first", message: "Enter the chama name in the Members tab, then add members.", toMembers: true}
	case errors.Is(err, errNotConfigured):
		return friendly{"Settings needed", "Enter the server address and treasurer token in Settings.", true, false}
	case errors.Is(err, client.ErrInvalidConfig):
		return friendly{"Check settings", err.Error(), true, false}
	case errors.Is(err, client.ErrUnauthorized):
		return friendly{"Token rejected", "The server did not accept the treasurer token. Check it in Settings.", true, false}
	case errors.Is(err, client.ErrRangeTooLarge):
		return friendly{"Too many payments", "This period has too many payments to show. Choose a shorter period.", false, false}
	case errors.As(err, &bre):
		return friendly{"Filter not accepted", "The server rejected the filter: " + bre.Message, false, false}
	case errors.As(err, &se):
		return friendly{"Server problem", fmt.Sprintf("The server could not answer (HTTP %d). Try again later.", se.Code), false, false}
	case errors.As(err, &ae):
		return friendly{"Not saved", ae.Message, false, false}
	case errors.Is(err, context.DeadlineExceeded):
		return friendly{"Timed out", "The server took too long to answer. Check your connection and try again.", false, false}
	default:
		return friendly{"Could not load payments", "Could not reach the server. Check your connection and the server address, then try again.\n\nDetails: " + err.Error(), false, false}
	}
}
