package ui

import (
	"errors"
	"testing"
)

func TestParseKES(t *testing.T) {
	ok := []struct {
		in   string
		want int64
	}{
		{"2000", 200000},
		{" 2000 ", 200000},
		{"2,000.50", 200050},
		{"2000.5", 200050},
		{"0.01", 1},
		{"1,234,567.89", 123456789},
		{"100,000,000", 10_000_000_000},
	}
	for _, tt := range ok {
		got, err := parseKES(tt.in)
		if err != nil || got == nil || *got != tt.want {
			t.Errorf("parseKES(%q) = %v, %v; want %d", tt.in, got, err, tt.want)
		}
	}

	got, err := parseKES("   ")
	if err != nil || got != nil {
		t.Errorf("parseKES(blank) = %v, %v; want nil, nil", got, err)
	}

	bad := []string{"0", "0.00", "-5", "+5", "1e3", "1.234", "2,00", "20,00.00", "1.", ".5", "KES 100", "abc",
		"100,000,000.01", "99999999999999999999"}
	for _, in := range bad {
		if got, err := parseKES(in); !errors.Is(err, errInvalidKES) || got != nil {
			t.Errorf("parseKES(%q) = %v, %v; want errInvalidKES", in, got, err)
		}
	}
}
