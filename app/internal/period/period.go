// Package period models the date filters the app sends to the read API.
// All calendar maths happens in East Africa Time (UTC+3, no DST), matching
// the server.
package period

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// EAT is East Africa Time, a fixed UTC+3 zone.
var EAT = time.FixedZone("EAT", 3*3600)

const (
	// MonthLayout is the YYYY-MM layout used for custom months.
	MonthLayout = "2006-01"
	// DateLayout is the YYYY-MM-DD layout used for custom ranges.
	DateLayout = "2006-01-02"
	// MaxRangeDays mirrors the server's maximum inclusive span.
	MaxRangeDays = 366

	labelDate = "02 Jan 2006"
)

// Kind identifies how a Period was chosen.
type Kind int

// Period kinds.
const (
	KindThisMonth Kind = iota
	KindLastMonth
	KindMonth
	KindRange
)

// ErrInvalid is wrapped by every validation error from this package.
var ErrInvalid = errors.New("invalid period")

// Period is a resolved filter. For month kinds From is the first day of the
// month and To its last day; for ranges they are the inclusive dates. Both
// are midnight EAT.
type Period struct {
	Kind Kind
	From time.Time
	To   time.Time
}

// ThisMonth returns the EAT calendar month containing now.
func ThisMonth(now time.Time) Period {
	start := monthStart(now)
	return Period{Kind: KindThisMonth, From: start, To: start.AddDate(0, 1, -1)}
}

// LastMonth returns the EAT calendar month before the one containing now.
func LastMonth(now time.Time) Period {
	start := monthStart(now).AddDate(0, -1, 0)
	return Period{Kind: KindLastMonth, From: start, To: start.AddDate(0, 1, -1)}
}

// CustomMonth parses a YYYY-MM month.
func CustomMonth(month string) (Period, error) {
	m, err := time.ParseInLocation(MonthLayout, strings.TrimSpace(month), EAT)
	if err != nil {
		return Period{}, fmt.Errorf("%w: month must be YYYY-MM", ErrInvalid)
	}
	return Period{Kind: KindMonth, From: m, To: m.AddDate(0, 1, -1)}, nil
}

// CustomRange parses inclusive YYYY-MM-DD dates. from must not be after to
// and the span must be at most MaxRangeDays days.
func CustomRange(from, to string) (Period, error) {
	start, err := time.ParseInLocation(DateLayout, strings.TrimSpace(from), EAT)
	if err != nil {
		return Period{}, fmt.Errorf("%w: from must be YYYY-MM-DD", ErrInvalid)
	}
	last, err := time.ParseInLocation(DateLayout, strings.TrimSpace(to), EAT)
	if err != nil {
		return Period{}, fmt.Errorf("%w: to must be YYYY-MM-DD", ErrInvalid)
	}
	if start.After(last) {
		return Period{}, fmt.Errorf("%w: from must not be after to", ErrInvalid)
	}
	if last.AddDate(0, 0, 1).Sub(start) > MaxRangeDays*24*time.Hour {
		return Period{}, fmt.Errorf("%w: range must be at most %d days", ErrInvalid, MaxRangeDays)
	}
	return Period{Kind: KindRange, From: start, To: last}, nil
}

// Values returns the query parameters for GET /api/payments: month=YYYY-MM
// for month kinds, from/to for ranges.
func (p Period) Values() url.Values {
	v := url.Values{}
	if p.Kind == KindRange {
		v.Set("from", p.FromDate())
		v.Set("to", p.ToDate())
		return v
	}
	v.Set("month", p.From.In(EAT).Format(MonthLayout))
	return v
}

// FromDate returns From as YYYY-MM-DD.
func (p Period) FromDate() string { return p.From.In(EAT).Format(DateLayout) }

// ToDate returns To as YYYY-MM-DD.
func (p Period) ToDate() string { return p.To.In(EAT).Format(DateLayout) }

// Label returns a human-readable description, e.g. "This month (December 2026)".
func (p Period) Label() string {
	month := p.From.In(EAT).Format("January 2006")
	switch p.Kind {
	case KindThisMonth:
		return "This month (" + month + ")"
	case KindLastMonth:
		return "Last month (" + month + ")"
	case KindMonth:
		return month
	default:
		return p.From.In(EAT).Format(labelDate) + " – " + p.To.In(EAT).Format(labelDate)
	}
}

func monthStart(t time.Time) time.Time {
	t = t.In(EAT)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, EAT)
}
