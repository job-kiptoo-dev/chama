package ui

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// maxContributionCents mirrors the server's limit (KES 100,000,000.00).
const maxContributionCents int64 = 10_000_000_000

// errInvalidKES is returned by parseKES.
var errInvalidKES = errors.New("enter an amount in KES such as 2000 or 2,000.50")

// kesRe mirrors the server's payments.ParseAmount: plain digits or digits
// grouped by commas in threes, then at most two decimal places.
var kesRe = regexp.MustCompile(`^([0-9]+|[0-9]{1,3}(,[0-9]{3})+)(\.([0-9]{1,2}))?$`)

// parseKES parses a shilling amount typed by the user into cents with
// integer arithmetic. "" means no amount (nil). Zero, negative, exponent
// forms, more than two decimals and amounts over KES 100,000,000 are
// rejected.
func parseKES(s string) (*int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	m := kesRe.FindStringSubmatch(s)
	if m == nil {
		return nil, errInvalidKES
	}
	whole, err := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
	if err != nil || whole > (math.MaxInt64-99)/100 {
		return nil, errInvalidKES
	}
	var frac int64
	if f := m[4]; f != "" {
		if len(f) == 1 {
			f += "0"
		}
		if frac, err = strconv.ParseInt(f, 10, 64); err != nil {
			return nil, errInvalidKES
		}
	}
	cents := whole*100 + frac
	if cents <= 0 || cents > maxContributionCents {
		return nil, errInvalidKES
	}
	return &cents, nil
}
