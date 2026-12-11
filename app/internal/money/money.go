// Package money formats integer cent amounts as Kenyan shillings.
package money

import (
	"strconv"
	"strings"
)

// FormatKES formats cents as "KES 1,234.50". Negative amounts render as
// "KES -1,234.50".
func FormatKES(cents int64) string {
	return "KES " + format(cents, true)
}

// Decimal formats cents as a plain decimal without grouping, e.g. "1234.50".
// It suits machine-readable output such as CSV.
func Decimal(cents int64) string {
	return format(cents, false)
}

func format(cents int64, group bool) string {
	neg := cents < 0
	// Convert via uint64 so math.MinInt64 does not overflow on negation.
	abs := uint64(cents)
	if neg {
		abs = -abs
	}
	whole := strconv.FormatUint(abs/100, 10)
	frac := abs % 100

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	if group {
		b.WriteString(groupThousands(whole))
	} else {
		b.WriteString(whole)
	}
	b.WriteByte('.')
	if frac < 10 {
		b.WriteByte('0')
	}
	b.WriteString(strconv.FormatUint(frac, 10))
	return b.String()
}

func groupThousands(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	lead := len(digits) % 3
	if lead > 0 {
		b.WriteString(digits[:lead])
	}
	for i := lead; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}
