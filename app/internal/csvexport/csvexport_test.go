package csvexport

import (
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	"chama/app/internal/client"
	"chama/app/internal/period"
)

func sampleReport() client.Report {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, period.EAT)
	return client.Report{
		From:       "2026-12-01",
		To:         "2026-12-31",
		TotalCents: 175050,
		Count:      3,
		ByPayer: []client.PayerTotal{
			{Name: "Doe, \"JJ\" John", TotalCents: 125050, Count: 1},
			{Name: "=HYPERLINK(\"x\")", TotalCents: 50000, Count: 2},
		},
		Payments: []client.Payment{
			{TransID: "RKTQDM7W6S", Name: "Doe, \"JJ\" John", AmountCents: 125050, TransTime: t0, ShortCode: "600000"},
			// Out of order on purpose; output must be newest first.
			{TransID: "RKTQDM7W6U", Name: "@SUM(A1)", AmountCents: 25000, TransTime: t0.Add(48 * time.Hour), ShortCode: "600000"},
			// A UTC time must still be written in EAT.
			{TransID: "RKTQDM7W6T", Name: "=HYPERLINK(\"x\")", AmountCents: 25000, TransTime: time.Date(2026, 12, 2, 7, 15, 0, 0, time.UTC), ShortCode: "600000"},
		},
	}
}

func TestWrite(t *testing.T) {
	var b strings.Builder
	if err := Write(&b, sampleReport()); err != nil {
		t.Fatalf("Write: %v", err)
	}
	want := strings.Join([]string{
		"trans_id,date,name,amount_kes,short_code",
		"RKTQDM7W6U,2026-12-03 09:00:00,'@SUM(A1),250.00,600000",
		`RKTQDM7W6T,2026-12-02 10:15:00,"'=HYPERLINK(""x"")",250.00,600000`,
		`RKTQDM7W6S,2026-12-01 09:00:00,"Doe, ""JJ"" John",1250.50,600000`,
		"",
		"payer,total_kes,count",
		`"Doe, ""JJ"" John",1250.50,1`,
		`"'=HYPERLINK(""x"")",500.00,2`,
		"",
	}, "\n")
	if got := b.String(); got != want {
		t.Errorf("csv mismatch:\n got:\n%s\nwant:\n%s", got, want)
	}

	// The output must parse back as CSV (blank line skipped by the reader).
	r := csv.NewReader(strings.NewReader(b.String()))
	r.FieldsPerRecord = -1
	recs, err := r.ReadAll()
	if err != nil {
		t.Fatalf("re-read csv: %v", err)
	}
	if len(recs) != 7 || recs[3][2] != `Doe, "JJ" John` {
		t.Errorf("records = %q", recs)
	}
}

func TestWriteEmpty(t *testing.T) {
	var b strings.Builder
	if err := Write(&b, client.Report{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	want := "trans_id,date,name,amount_kes,short_code\n\npayer,total_kes,count\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWritePropagatesErrors(t *testing.T) {
	err := Write(failWriter{}, sampleReport())
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v, want disk full", err)
	}
}

func TestSanitize(t *testing.T) {
	tests := map[string]string{
		"":             "",
		"Jane":         "Jane",
		"=1+2":         "'=1+2",
		"+254700":      "'+254700",
		"-5":           "'-5",
		"@cmd":         "'@cmd",
		"\tTab":        "'\tTab",
		"\rCR":         "'\rCR",
		"a=b":          "a=b",
		"1250.50":      "1250.50",
		" =leading sp": " =leading sp",
	}
	for in, want := range tests {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFilename(t *testing.T) {
	tests := []struct{ from, to, want string }{
		{"2026-12-01", "2026-12-31", "chama-payments-2026-12-01_2026-12-31.csv"},
		{"../etc", "2026/12/31", "chama-payments-_______2026_12_31.csv"},
		{"", "", "chama-payments-unknown_unknown.csv"},
	}
	for _, tt := range tests {
		if got := Filename(tt.from, tt.to); got != tt.want {
			t.Errorf("Filename(%q, %q) = %q, want %q", tt.from, tt.to, got, tt.want)
		}
	}
}
