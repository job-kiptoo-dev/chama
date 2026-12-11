// Package payments holds the payment model and pure parsing, normalization
// and aggregation helpers. It has no I/O.
package payments

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// EAT is East Africa Time (UTC+3, no DST), the zone of Daraja timestamps.
var EAT = time.FixedZone("EAT", 3*3600)

// TransTimeLayout is the Daraja TransTime layout (yyyyMMddHHmmss).
const TransTimeLayout = "20060102150405"

// UnknownPayer is the display name used when no name parts are present.
const UnknownPayer = "Unknown"

// Payment is a single stored C2B payment.
type Payment struct {
	TransID         string
	TransactionType string
	AmountCents     int64
	TransTime       time.Time
	ShortCode       string
	BillRef         string
	FirstName       string
	MiddleName      string
	LastName        string
	PayerName       string
	PayerKey        string
	MSISDN          string
}

var (
	// ErrInvalidAmount is returned by ParseAmount.
	ErrInvalidAmount = errors.New("invalid amount")
	// ErrInvalidTransTime is returned by ParseTransTime.
	ErrInvalidTransTime = errors.New("invalid trans time")
	// ErrInvalidTransID is returned by ValidateTransID.
	ErrInvalidTransID = errors.New("invalid trans id")
)

var (
	// Integer part: plain digits, or digits grouped by commas in threes.
	amountRe  = regexp.MustCompile(`^([0-9]+|[0-9]{1,3}(,[0-9]{3})+)(\.([0-9]{1,2}))?$`)
	transIDRe = regexp.MustCompile(`^[A-Z0-9]{8,20}$`)
)

// ParseAmount parses a decimal amount such as "10.00" or "1,234.5" into
// cents using exact integer arithmetic. It rejects values <= 0, more than
// two decimal places, exponent forms, signs and anything non-numeric.
func ParseAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	m := amountRe.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%w: not a plain decimal with at most 2 places", ErrInvalidAmount)
	}
	whole, err := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: integer part out of range", ErrInvalidAmount)
	}
	var frac int64
	if f := m[4]; f != "" {
		if len(f) == 1 {
			f += "0"
		}
		frac, err = strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: bad fraction", ErrInvalidAmount)
		}
	}
	if whole > (math.MaxInt64-frac)/100 {
		return 0, fmt.Errorf("%w: out of range", ErrInvalidAmount)
	}
	cents := whole*100 + frac
	if cents <= 0 {
		return 0, fmt.Errorf("%w: must be greater than zero", ErrInvalidAmount)
	}
	return cents, nil
}

// ParseTransTime parses a Daraja TransTime (yyyyMMddHHmmss) in EAT.
func ParseTransTime(s string) (time.Time, error) {
	t, err := time.ParseInLocation(TransTimeLayout, strings.TrimSpace(s), EAT)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: want yyyyMMddHHmmss", ErrInvalidTransTime)
	}
	return t, nil
}

// ValidateTransID checks a Daraja TransID against ^[A-Z0-9]{8,20}$.
func ValidateTransID(id string) error {
	if !transIDRe.MatchString(id) {
		return fmt.Errorf("%w: want 8-20 uppercase letters or digits", ErrInvalidTransID)
	}
	return nil
}

// NormalizeName trims the parts, collapses internal whitespace and joins
// them with single spaces. It returns the title-cased display name ("Unknown"
// when empty) and the upper-cased grouping key.
func NormalizeName(first, middle, last string) (name, key string) {
	words := strings.Fields(strings.Join([]string{first, middle, last}, " "))
	if len(words) == 0 {
		return UnknownPayer, strings.ToUpper(UnknownPayer)
	}
	for i, w := range words {
		words[i] = titleWord(w)
	}
	name = strings.Join(words, " ")
	return name, strings.ToUpper(name)
}

func titleWord(w string) string {
	r, size := utf8.DecodeRuneInString(w)
	if r == utf8.RuneError && size <= 1 {
		return strings.ToLower(w)
	}
	return string(unicode.ToTitle(r)) + strings.ToLower(w[size:])
}
