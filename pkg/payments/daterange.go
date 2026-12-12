package payments

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// DateLayout is the YYYY-MM-DD layout used for from/to.
const DateLayout = "2006-01-02"

// MonthLayout is the YYYY-MM layout used for month.
const MonthLayout = "2006-01"

// MaxRangeDays is the longest allowed range, counted in whole days.
const MaxRangeDays = 366

// ErrInvalidRange is returned by ParseRange.
var ErrInvalidRange = errors.New("invalid range")

// Range is a half-open time range [Start, End) aligned to EAT midnights.
type Range struct {
	Start time.Time
	End   time.Time
}

// FromDate returns the inclusive first day as YYYY-MM-DD.
func (r Range) FromDate() string { return r.Start.In(EAT).Format(DateLayout) }

// ToDate returns the inclusive last day as YYYY-MM-DD.
func (r Range) ToDate() string { return r.End.In(EAT).AddDate(0, 0, -1).Format(DateLayout) }

// ParseRange builds a range from query values. Accepted forms:
//   - from and to (both YYYY-MM-DD, inclusive, EAT)
//   - month (YYYY-MM)
//   - nothing: the current EAT month relative to now
//
// Mixing month with from/to, or giving only one of from/to, is an error.
// The range must span at most MaxRangeDays days and from must not be after
// to. The result is [from, to+1day).
func ParseRange(from, to, month string, now time.Time) (Range, error) {
	from, to, month = strings.TrimSpace(from), strings.TrimSpace(to), strings.TrimSpace(month)
	switch {
	case month != "" && (from != "" || to != ""):
		return Range{}, fmt.Errorf("%w: use either month or from/to, not both", ErrInvalidRange)
	case month != "":
		m, err := time.ParseInLocation(MonthLayout, month, EAT)
		if err != nil {
			return Range{}, fmt.Errorf("%w: month must be YYYY-MM", ErrInvalidRange)
		}
		return MonthRange(m), nil
	case from == "" && to == "":
		return MonthRange(now), nil
	case from == "" || to == "":
		return Range{}, fmt.Errorf("%w: from and to must be given together", ErrInvalidRange)
	}

	start, err := time.ParseInLocation(DateLayout, from, EAT)
	if err != nil {
		return Range{}, fmt.Errorf("%w: from must be YYYY-MM-DD", ErrInvalidRange)
	}
	last, err := time.ParseInLocation(DateLayout, to, EAT)
	if err != nil {
		return Range{}, fmt.Errorf("%w: to must be YYYY-MM-DD", ErrInvalidRange)
	}
	if start.After(last) {
		return Range{}, fmt.Errorf("%w: from must not be after to", ErrInvalidRange)
	}
	end := last.AddDate(0, 0, 1)
	if end.Sub(start) > MaxRangeDays*24*time.Hour {
		return Range{}, fmt.Errorf("%w: range must be at most %d days", ErrInvalidRange, MaxRangeDays)
	}
	return Range{Start: start, End: end}, nil
}

// MonthRange returns the EAT calendar month containing t.
func MonthRange(t time.Time) Range {
	t = t.In(EAT)
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, EAT)
	return Range{Start: start, End: start.AddDate(0, 1, 0)}
}

// IsCalendarMonth reports whether r is exactly one EAT calendar month: Start
// is the 1st at 00:00 EAT and End is one month later.
func (r Range) IsCalendarMonth() bool {
	s := r.Start.In(EAT)
	if s.Day() != 1 || s.Hour() != 0 || s.Minute() != 0 || s.Second() != 0 || s.Nanosecond() != 0 {
		return false
	}
	return r.End.Equal(s.AddDate(0, 1, 0))
}
