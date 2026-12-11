package payments

import (
	"errors"
	"testing"
	"time"
)

func TestParseAmount(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{in: "10.00", want: 1000},
		{in: "10", want: 1000},
		{in: "10.5", want: 1050},
		{in: "0.01", want: 1},
		{in: " 250.75 ", want: 25075},
		{in: "1,234.50", want: 123450},
		{in: "1,234,567", want: 123456700},
		{in: "92233720368547758.07", want: 9223372036854775807},
		{in: "92233720368547758.08", wantErr: true},
		{in: "99999999999999999999", wantErr: true},
		{in: "0", wantErr: true},
		{in: "0.00", wantErr: true},
		{in: "-5.00", wantErr: true},
		{in: "+5.00", wantErr: true},
		{in: "10.001", wantErr: true},
		{in: "1e3", wantErr: true},
		{in: "1E3", wantErr: true},
		{in: "abc", wantErr: true},
		{in: "", wantErr: true},
		{in: ".50", wantErr: true},
		{in: "10.", wantErr: true},
		{in: "1,23.00", wantErr: true},
		{in: "12,34", wantErr: true},
		{in: ",100", wantErr: true},
		{in: "NaN", wantErr: true},
		{in: "0x10", wantErr: true},
		{in: "10.00 KES", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseAmount(tt.in)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidAmount) {
					t.Fatalf("ParseAmount(%q) err = %v, want ErrInvalidAmount", tt.in, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseAmount(%q) unexpected error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("ParseAmount(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseTransTime(t *testing.T) {
	got, err := ParseTransTime("20261201090000")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, off := got.Zone(); off != 3*3600 {
		t.Errorf("offset = %d, want EAT", off)
	}

	for _, bad := range []string{"", "2026-12-01", "20261301090000", "2026120109000", "202612010900000", "20261201250000"} {
		if _, err := ParseTransTime(bad); !errors.Is(err, ErrInvalidTransTime) {
			t.Errorf("ParseTransTime(%q) err = %v, want ErrInvalidTransTime", bad, err)
		}
	}
}

func TestValidateTransID(t *testing.T) {
	tests := []struct {
		in string
		ok bool
	}{
		{"RKTQDM7W6S", true},
		{"ABCDEFGH", true},
		{"ABCDEFGHIJ0123456789", true},
		{"ABCDEFG", false},
		{"ABCDEFGHIJ01234567890", false},
		{"rktqdm7w6s", false},
		{"RKTQ-DM7W6S", false},
		{"", false},
		{"RKTQDM7W6S ", false},
	}
	for _, tt := range tests {
		err := ValidateTransID(tt.in)
		if tt.ok && err != nil {
			t.Errorf("ValidateTransID(%q) = %v, want nil", tt.in, err)
		}
		if !tt.ok && !errors.Is(err, ErrInvalidTransID) {
			t.Errorf("ValidateTransID(%q) = %v, want ErrInvalidTransID", tt.in, err)
		}
	}
}

func TestNormalizeName(t *testing.T) {
	tests := []struct {
		name                string
		first, middle, last string
		wantName, wantKey   string
	}{
		{"all parts", "JOHN", "kamau", "Doe", "John Kamau Doe", "JOHN KAMAU DOE"},
		{"first only", "  jane ", "", "", "Jane", "JANE"},
		{"collapses whitespace", " mary\t ann ", "  ", "  wanjiru  ", "Mary Ann Wanjiru", "MARY ANN WANJIRU"},
		{"empty", "", " ", "\t", "Unknown", "UNKNOWN"},
		{"unicode", "éLODIE", "", "", "Élodie", "ÉLODIE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, key := NormalizeName(tt.first, tt.middle, tt.last)
			if name != tt.wantName || key != tt.wantKey {
				t.Errorf("NormalizeName = (%q, %q), want (%q, %q)", name, key, tt.wantName, tt.wantKey)
			}
		})
	}
}
