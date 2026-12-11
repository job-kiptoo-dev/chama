package payments

import (
	"errors"
	"testing"
	"time"
)

func TestParseRange(t *testing.T) {
	// 2026-12-31 22:30 UTC is already 2027-01-01 01:30 in EAT.
	now := time.Date(2026, 12, 31, 22, 30, 0, 0, time.UTC)
	eat := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, EAT) }

	tests := []struct {
		name            string
		from, to, month string
		wantStart       time.Time
		wantEnd         time.Time
		wantFrom        string
		wantTo          string
		wantErr         bool
	}{
		{
			name:      "default is current EAT month",
			wantStart: eat(2027, 1, 1), wantEnd: eat(2027, 2, 1),
			wantFrom: "2027-01-01", wantTo: "2027-01-31",
		},
		{
			name: "month", month: "2026-12",
			wantStart: eat(2026, 12, 1), wantEnd: eat(2027, 1, 1),
			wantFrom: "2026-12-01", wantTo: "2026-12-31",
		},
		{
			name: "leap february", month: "2028-02",
			wantStart: eat(2028, 2, 1), wantEnd: eat(2028, 3, 1),
			wantFrom: "2028-02-01", wantTo: "2028-02-29",
		},
		{
			name: "from to inclusive", from: "2026-12-05", to: "2026-12-10",
			wantStart: eat(2026, 12, 5), wantEnd: eat(2026, 12, 11),
			wantFrom: "2026-12-05", wantTo: "2026-12-10",
		},
		{
			name: "single day", from: "2026-12-05", to: "2026-12-05",
			wantStart: eat(2026, 12, 5), wantEnd: eat(2026, 12, 6),
			wantFrom: "2026-12-05", wantTo: "2026-12-05",
		},
		{
			name: "exactly 366 days", from: "2028-01-01", to: "2028-12-31",
			wantStart: eat(2028, 1, 1), wantEnd: eat(2029, 1, 1),
			wantFrom: "2028-01-01", wantTo: "2028-12-31",
		},
		{name: "367 days", from: "2026-01-01", to: "2027-01-02", wantErr: true},
		{name: "from after to", from: "2026-12-10", to: "2026-12-09", wantErr: true},
		{name: "only from", from: "2026-12-10", wantErr: true},
		{name: "only to", to: "2026-12-10", wantErr: true},
		{name: "month with from", month: "2026-12", from: "2026-12-01", wantErr: true},
		{name: "bad month", month: "2026-13", wantErr: true},
		{name: "bad month format", month: "2026-12-01", wantErr: true},
		{name: "bad from", from: "2026/12/01", to: "2026-12-02", wantErr: true},
		{name: "bad to", from: "2026-12-01", to: "2026-02-30", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ParseRange(tt.from, tt.to, tt.month, now)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidRange) {
					t.Fatalf("err = %v, want ErrInvalidRange", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !r.Start.Equal(tt.wantStart) || !r.End.Equal(tt.wantEnd) {
				t.Errorf("range = [%v, %v), want [%v, %v)", r.Start, r.End, tt.wantStart, tt.wantEnd)
			}
			if r.FromDate() != tt.wantFrom || r.ToDate() != tt.wantTo {
				t.Errorf("dates = %s..%s, want %s..%s", r.FromDate(), r.ToDate(), tt.wantFrom, tt.wantTo)
			}
		})
	}
}
