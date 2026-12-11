package daraja

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// StorageSafeJSON returns a copy of a JSON callback body that Postgres jsonb
// accepts. jsonb rejects \u0000 escapes, unpaired UTF-16 surrogate escapes and
// invalid UTF-8, all of which encoding/json accepts. A body without those is
// returned unchanged (changed is false). Otherwise the body is decoded and
// re-encoded: invalid UTF-8 and lone surrogates become U+FFFD and NUL
// characters are removed from all keys and string values. Numbers keep their
// original text. If cleaning makes two keys of one object equal, or the body
// has data after the first JSON value, the body is rejected rather than
// letting one value win arbitrarily. Any failure wraps ErrInvalidPayload.
func StorageSafeJSON(raw []byte) (out []byte, changed bool, err error) {
	if utf8.Valid(raw) && !hasUnsafeEscape(raw) {
		return raw, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false, fmt.Errorf("%w: malformed JSON", ErrInvalidPayload)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false, fmt.Errorf("%w: trailing data after JSON value", ErrInvalidPayload)
	}
	clean, err := sanitizeValue(v)
	if err != nil {
		return nil, false, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(clean); err != nil {
		return nil, false, fmt.Errorf("%w: re-encode: %v", ErrInvalidPayload, err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), true, nil
}

// CleanText makes s safe for a Postgres text column: invalid UTF-8 becomes
// U+FFFD and NUL characters are removed.
func CleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// sanitizeValue applies CleanText to every key and string value in v. Two
// keys of one object that clean to the same key are rejected, since keeping
// either value would depend on map iteration order.
func sanitizeValue(v any) (any, error) {
	switch t := v.(type) {
	case string:
		return CleanText(t), nil
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			ck := CleanText(k)
			if _, dup := m[ck]; dup {
				return nil, fmt.Errorf("%w: key collision after sanitising", ErrInvalidPayload)
			}
			cv, err := sanitizeValue(val)
			if err != nil {
				return nil, err
			}
			m[ck] = cv
		}
		return m, nil
	case []any:
		for i, val := range t {
			cv, err := sanitizeValue(val)
			if err != nil {
				return nil, err
			}
			t[i] = cv
		}
		return t, nil
	default:
		return v, nil
	}
}

// hasUnsafeEscape reports whether raw contains a \u0000 escape or a \u
// surrogate escape that is not part of a valid high+low pair. It walks
// backslash escapes so an escaped backslash followed by "u0000" is not
// mistaken for an escape.
func hasUnsafeEscape(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if i+1 >= len(raw) {
			return false
		}
		if raw[i+1] != 'u' {
			i++ // skip the escaped character
			continue
		}
		r, ok := hex4(raw, i+2)
		if !ok {
			i++
			continue
		}
		switch {
		case r == 0:
			return true
		case r >= 0xDC00 && r <= 0xDFFF:
			return true // low surrogate without a preceding high surrogate
		case r >= 0xD800 && r <= 0xDBFF:
			if i+11 < len(raw) && raw[i+6] == '\\' && raw[i+7] == 'u' {
				if lo, ok := hex4(raw, i+8); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					i += 11 // consume the whole pair
					continue
				}
			}
			return true
		}
		i += 5
	}
	return false
}

// hex4 parses four hex digits starting at raw[at].
func hex4(raw []byte, at int) (rune, bool) {
	if at+4 > len(raw) {
		return 0, false
	}
	var r rune
	for _, c := range raw[at : at+4] {
		r <<= 4
		switch {
		case c >= '0' && c <= '9':
			r |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			r |= rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			r |= rune(c-'A') + 10
		default:
			return 0, false
		}
	}
	return r, true
}
