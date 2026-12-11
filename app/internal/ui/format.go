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

// paymentRowText returns name, amount, transaction code and date for a row.
func paymentRowText(p client.Payment) (name, amount, code, date string) {
	return p.Name, money.FormatKES(p.AmountCents), p.TransID, p.TransTime.In(period.EAT).Format(rowDateLayout)
}

// payerRowText returns name, total and payment count for a totals row.
func payerRowText(pt client.PayerTotal) (name, total, count string) {
	return pt.Name, money.FormatKES(pt.TotalCents), countText(pt.Count)
}

// summaryText is the header above both lists.
func summaryText(r client.Report) string {
	return "Total " + money.FormatKES(r.TotalCents) + " · " + countText(r.Count)
}

func countText(n int) string {
	if n == 1 {
		return "1 payment"
	}
	return strconv.Itoa(n) + " payments"
}

// friendly maps an error to a dialog title and message, and reports whether
// the user should be sent to Settings.
type friendly struct {
	title      string
	message    string
	toSettings bool
}

func friendlyError(err error) friendly {
	var bre *client.BadRequestError
	var se *client.StatusError
	switch {
	case errors.Is(err, errNotConfigured):
		return friendly{"Settings needed", "Enter the server address and treasurer token in Settings.", true}
	case errors.Is(err, client.ErrInvalidConfig):
		return friendly{"Check settings", err.Error(), true}
	case errors.Is(err, client.ErrUnauthorized):
		return friendly{"Token rejected", "The server did not accept the treasurer token. Check it in Settings.", true}
	case errors.Is(err, client.ErrRangeTooLarge):
		return friendly{"Too many payments", "This period has too many payments to show. Choose a shorter period.", false}
	case errors.As(err, &bre):
		return friendly{"Filter not accepted", "The server rejected the filter: " + bre.Message, false}
	case errors.As(err, &se):
		return friendly{"Server problem", fmt.Sprintf("The server could not answer (HTTP %d). Try again later.", se.Code), false}
	case errors.Is(err, context.DeadlineExceeded):
		return friendly{"Timed out", "The server took too long to answer. Check your connection and try again.", false}
	default:
		return friendly{"Could not load payments", "Could not reach the server. Check your connection and the server address, then try again.\n\nDetails: " + err.Error(), false}
	}
}
