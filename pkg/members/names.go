package members

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxNameRunes is the longest allowed member or chama name, in runes.
const MaxNameRunes = 80

// minTokenRunes is the shortest name token that takes part in matching, so
// initials such as the "J" in "J Kamau" are ignored.
const minTokenRunes = 2

// ErrInvalidName is returned by NormalizeName. Its message never contains
// the rejected input.
var ErrInvalidName = errors.New("invalid name")

// NormalizeName trims s and collapses internal whitespace to single spaces.
// The result must be valid UTF-8 without control characters, 1 to
// MaxNameRunes runes long, and have a non-empty MatchKey.
func NormalizeName(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidName)
	}
	name := strings.Join(strings.Fields(s), " ")
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: contains control characters", ErrInvalidName)
		}
	}
	n := utf8.RuneCountInString(name)
	switch {
	case n == 0:
		return "", fmt.Errorf("%w: must not be empty", ErrInvalidName)
	case n > MaxNameRunes:
		return "", fmt.Errorf("%w: longer than %d characters", ErrInvalidName, MaxNameRunes)
	}
	if MatchKey(name) == "" {
		return "", fmt.Errorf("%w: needs a word of at least %d letters or digits", ErrInvalidName, minTokenRunes)
	}
	return name, nil
}

// Tokens splits s into upper-cased words for matching. Any rune that is not
// a letter or digit separates words; words shorter than two runes are
// dropped. The result is deduplicated and sorted, so word order and repeats
// do not matter.
func Tokens(s string) []string {
	fields := strings.FieldsFunc(strings.ToUpper(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	seen := make(map[string]bool, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if utf8.RuneCountInString(f) < minTokenRunes || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// MatchKey is the canonical form of a name: its Tokens joined by spaces.
// Two names with the same key are treated as the same person.
func MatchKey(s string) string {
	return strings.Join(Tokens(s), " ")
}
