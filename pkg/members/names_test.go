package members

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestTokensAndMatchKey(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "case and space folding", in: "  jane   WANJIRU kamau ", want: []string{"JANE", "KAMAU", "WANJIRU"}},
		{name: "order insensitive", in: "Kamau Jane Wanjiru", want: []string{"JANE", "KAMAU", "WANJIRU"}},
		{name: "hyphen splits", in: "Mary-Anne Achieng", want: []string{"ACHIENG", "ANNE", "MARY"}},
		{name: "apostrophe splits", in: "O'Brien Otieno", want: []string{"BRIEN", "OTIENO"}},
		{name: "one-rune token dropped", in: "J Kamau", want: []string{"KAMAU"}},
		{name: "dedupe", in: "Jane jane JANE Doe", want: []string{"DOE", "JANE"}},
		{name: "digits kept", in: "Group 42", want: []string{"42", "GROUP"}},
		{name: "non-ASCII letters", in: "Zoë Müller", want: []string{"MÜLLER", "ZOË"}},
		{name: "empty", in: "", want: []string{}},
		{name: "only initials", in: "J K", want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Tokens(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Tokens(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if key := MatchKey(tt.in); key != strings.Join(tt.want, " ") {
				t.Errorf("MatchKey(%q) = %q", tt.in, key)
			}
		})
	}
}

func TestMatchKeyEquivalence(t *testing.T) {
	if MatchKey("jane kamau") != MatchKey("KAMAU,  Jane") {
		t.Error("case, punctuation and order must not change the key")
	}
}

func TestNormalizeName(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "trim and collapse", in: "  Jane \t Wanjiru\n Kamau  ", want: "Jane Wanjiru Kamau"},
		{name: "keeps case", in: "jane KAMAU", want: "jane KAMAU"},
		{name: "initial plus word", in: "J Kamau", want: "J Kamau"},
		{name: "exactly 80 runes", in: strings.Repeat("é", MaxNameRunes), want: strings.Repeat("é", MaxNameRunes)},
		{name: "81 runes", in: strings.Repeat("é", MaxNameRunes+1), wantErr: true},
		{name: "empty", in: "   ", wantErr: true},
		{name: "control rune", in: "Jane\x00Kamau", wantErr: true},
		{name: "bell control rune", in: "Jane \u0007Kamau", wantErr: true},
		{name: "invalid UTF-8", in: "Jane \xff Kamau", wantErr: true},
		{name: "only initials", in: "J K", wantErr: true},
		{name: "only punctuation", in: "-- ''", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeName(tt.in)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidName) {
					t.Fatalf("err = %v, want ErrInvalidName", err)
				}
				if got != "" {
					t.Errorf("got %q alongside an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("NormalizeName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizeNameErrorNeverEchoesInput(t *testing.T) {
	inputs := []string{
		"l3akv4lue\x00",
		"l3akv4lue \xff",
		strings.Repeat("l3akv4lue", 10),
		"l \u0007 3",
	}
	for _, in := range inputs {
		_, err := NormalizeName(in)
		if err == nil {
			t.Fatalf("expected error for %q", in)
		}
		if strings.Contains(err.Error(), "l3akv4lue") || strings.Contains(err.Error(), in) {
			t.Errorf("error %q echoes the input", err.Error())
		}
	}
}
