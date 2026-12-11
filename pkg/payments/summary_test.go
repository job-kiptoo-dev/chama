package payments

import (
	"reflect"
	"testing"
)

func TestSummarize(t *testing.T) {
	p := func(key, name string, cents int64) Payment {
		return Payment{PayerKey: key, PayerName: name, AmountCents: cents}
	}
	tests := []struct {
		name string
		in   []Payment
		want Summary
	}{
		{
			name: "empty",
			in:   nil,
			want: Summary{ByPayer: []PayerTotal{}},
		},
		{
			name: "groups by key and sorts by total desc then name asc",
			in: []Payment{
				p("JANE", "Jane", 500),
				p("JOHN DOE", "John Doe", 1000),
				p("ALICE", "Alice", 1000),
				p("JANE", "Jane", 700),
				p("BOB", "Bob", 100),
			},
			want: Summary{
				TotalCents: 3300,
				Count:      5,
				ByPayer: []PayerTotal{
					{Name: "Jane", TotalCents: 1200, Count: 2},
					{Name: "Alice", TotalCents: 1000, Count: 1},
					{Name: "John Doe", TotalCents: 1000, Count: 1},
					{Name: "Bob", TotalCents: 100, Count: 1},
				},
			},
		},
		{
			name: "first name in list wins for a group",
			in: []Payment{
				p("UNKNOWN", "Unknown", 100),
				p("UNKNOWN", "Unknown", 200),
			},
			want: Summary{
				TotalCents: 300,
				Count:      2,
				ByPayer:    []PayerTotal{{Name: "Unknown", TotalCents: 300, Count: 2}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Summarize(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Summarize = %+v, want %+v", got, tt.want)
			}
		})
	}
}
