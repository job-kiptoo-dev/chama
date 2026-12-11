package money

import (
	"math"
	"testing"
)

func TestFormatKES(t *testing.T) {
	tests := []struct {
		cents int64
		want  string
	}{
		{0, "KES 0.00"},
		{1, "KES 0.01"},
		{10, "KES 0.10"},
		{99, "KES 0.99"},
		{100, "KES 1.00"},
		{123450, "KES 1,234.50"},
		{99999, "KES 999.99"},
		{100000, "KES 1,000.00"},
		{100000000, "KES 1,000,000.00"},
		{12345678901, "KES 123,456,789.01"},
		{-123450, "KES -1,234.50"},
		{math.MaxInt64, "KES 92,233,720,368,547,758.07"},
		{math.MinInt64, "KES -92,233,720,368,547,758.08"},
	}
	for _, tt := range tests {
		if got := FormatKES(tt.cents); got != tt.want {
			t.Errorf("FormatKES(%d) = %q, want %q", tt.cents, got, tt.want)
		}
	}
}

func TestDecimal(t *testing.T) {
	tests := []struct {
		cents int64
		want  string
	}{
		{0, "0.00"},
		{5, "0.05"},
		{123450, "1234.50"},
		{100000000, "1000000.00"},
		{-250, "-2.50"},
	}
	for _, tt := range tests {
		if got := Decimal(tt.cents); got != tt.want {
			t.Errorf("Decimal(%d) = %q, want %q", tt.cents, got, tt.want)
		}
	}
}
