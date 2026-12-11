package period

import (
	"errors"
	"net/url"
	"testing"
	"time"
)

func TestPresets(t *testing.T) {
	tests := []struct {
		name      string
		now       time.Time
		build     func(time.Time) Period
		wantFrom  string
		wantTo    string
		wantMonth string
		wantLabel string
	}{
		{
			name:      "this month",
			now:       time.Date(2026, 12, 11, 10, 0, 0, 0, EAT),
			build:     ThisMonth,
			wantFrom:  "2026-12-01",
			wantTo:    "2026-12-31",
			wantMonth: "2026-12",
			wantLabel: "This month (December 2026)",
		},
		{
			name:      "last month",
			now:       time.Date(2026, 12, 11, 10, 0, 0, 0, EAT),
			build:     LastMonth,
			wantFrom:  "2026-11-01",
			wantTo:    "2026-11-30",
			wantMonth: "2026-11",
			wantLabel: "Last month (November 2026)",
		},
		{
			name:      "last month rolls January back to December",
			now:       time.Date(2027, 1, 15, 12, 0, 0, 0, EAT),
			build:     LastMonth,
			wantFrom:  "2026-12-01",
			wantTo:    "2026-12-31",
			wantMonth: "2026-12",
			wantLabel: "Last month (December 2026)",
		},
		{
			name: "this month uses EAT, not UTC",
			// 2026-12-31 22:30 UTC is 2027-01-01 01:30 EAT.
			now:       time.Date(2026, 12, 31, 22, 30, 0, 0, time.UTC),
			build:     ThisMonth,
			wantFrom:  "2027-01-01",
			wantTo:    "2027-01-31",
			wantMonth: "2027-01",
			wantLabel: "This month (January 2027)",
		},
		{
			name:      "last month across UTC new year boundary",
			now:       time.Date(2026, 12, 31, 22, 30, 0, 0, time.UTC),
			build:     LastMonth,
			wantFrom:  "2026-12-01",
			wantTo:    "2026-12-31",
			wantMonth: "2026-12",
			wantLabel: "Last month (December 2026)",
		},
		{
			name:      "leap february",
			now:       time.Date(2028, 3, 5, 0, 0, 0, 0, EAT),
			build:     LastMonth,
			wantFrom:  "2028-02-01",
			wantTo:    "2028-02-29",
			wantMonth: "2028-02",
			wantLabel: "Last month (February 2028)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.build(tt.now)
			if p.FromDate() != tt.wantFrom || p.ToDate() != tt.wantTo {
				t.Errorf("dates = %s..%s, want %s..%s", p.FromDate(), p.ToDate(), tt.wantFrom, tt.wantTo)
			}
			want := url.Values{"month": {tt.wantMonth}}
			if got := p.Values().Encode(); got != want.Encode() {
				t.Errorf("Values = %s, want %s", got, want.Encode())
			}
			if got := p.Label(); got != tt.wantLabel {
				t.Errorf("Label = %q, want %q", got, tt.wantLabel)
			}
		})
	}
}

func TestCustomMonth(t *testing.T) {
	p, err := CustomMonth(" 2026-02 ")
	if err != nil {
		t.Fatalf("CustomMonth: %v", err)
	}
	if p.Kind != KindMonth || p.FromDate() != "2026-02-01" || p.ToDate() != "2026-02-28" {
		t.Errorf("got %+v (%s..%s)", p, p.FromDate(), p.ToDate())
	}
	if got := p.Values().Encode(); got != "month=2026-02" {
		t.Errorf("Values = %s", got)
	}
	if got := p.Label(); got != "February 2026" {
		t.Errorf("Label = %q", got)
	}

	for _, bad := range []string{"", "2026", "2026-13", "26-01", "2026-1", "2026-01-01", "abc"} {
		if _, err := CustomMonth(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("CustomMonth(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestCustomRange(t *testing.T) {
	p, err := CustomRange("2026-12-01", "2026-12-15")
	if err != nil {
		t.Fatalf("CustomRange: %v", err)
	}
	if p.Kind != KindRange {
		t.Errorf("Kind = %v", p.Kind)
	}
	want := url.Values{"from": {"2026-12-01"}, "to": {"2026-12-15"}}
	if got := p.Values().Encode(); got != want.Encode() {
		t.Errorf("Values = %s, want %s", got, want.Encode())
	}
	if got := p.Label(); got != "01 Dec 2026 – 15 Dec 2026" {
		t.Errorf("Label = %q", got)
	}

	// Single day and the maximum span (366 days in a leap year) are fine.
	if _, err := CustomRange("2026-12-01", "2026-12-01"); err != nil {
		t.Errorf("single day: %v", err)
	}
	if _, err := CustomRange("2028-01-01", "2028-12-31"); err != nil {
		t.Errorf("366 days: %v", err)
	}

	bad := []struct{ from, to string }{
		{"", "2026-12-01"},
		{"2026-12-01", ""},
		{"2026-12-32", "2026-12-31"},
		{"2026/12/01", "2026-12-31"},
		{"2026-12-02", "2026-12-01"},
		{"2026-01-01", "2027-01-02"}, // 367 days
	}
	for _, b := range bad {
		if _, err := CustomRange(b.from, b.to); !errors.Is(err, ErrInvalid) {
			t.Errorf("CustomRange(%q, %q) err = %v, want ErrInvalid", b.from, b.to, err)
		}
	}
}
