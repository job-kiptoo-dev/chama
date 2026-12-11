// Package csvexport writes a payments report as CSV for spreadsheets.
package csvexport

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"chama/app/internal/client"
	"chama/app/internal/money"
	"chama/app/internal/period"
)

// DateLayout is how payment times are written (EAT).
const DateLayout = "2006-01-02 15:04:05"

var (
	paymentsHeader = []string{"trans_id", "date", "name", "amount_kes", "short_code"}
	totalsHeader   = []string{"payer", "total_kes", "count"}
)

// Write writes the payments (newest first), a blank line, then per-payer
// totals. Every cell is guarded against spreadsheet formula injection.
func Write(w io.Writer, r client.Report) error {
	cw := csv.NewWriter(w)
	if err := writeRow(cw, paymentsHeader); err != nil {
		return err
	}
	for _, p := range r.NewestFirst() {
		row := []string{
			p.TransID,
			p.TransTime.In(period.EAT).Format(DateLayout),
			p.Name,
			money.Decimal(p.AmountCents),
			p.ShortCode,
		}
		if err := writeRow(cw, row); err != nil {
			return err
		}
	}
	// encoding/csv cannot emit a truly empty line, so flush and write it raw.
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("write csv: %w", err)
	}
	if _, err := io.WriteString(w, "\n"); err != nil {
		return fmt.Errorf("write csv: %w", err)
	}
	if err := writeRow(cw, totalsHeader); err != nil {
		return err
	}
	for _, pt := range r.ByPayer {
		row := []string{pt.Name, money.Decimal(pt.TotalCents), strconv.Itoa(pt.Count)}
		if err := writeRow(cw, row); err != nil {
			return err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("write csv: %w", err)
	}
	return nil
}

func writeRow(cw *csv.Writer, cells []string) error {
	safe := make([]string, len(cells))
	for i, c := range cells {
		safe[i] = Sanitize(c)
	}
	if err := cw.Write(safe); err != nil {
		return fmt.Errorf("write csv: %w", err)
	}
	return nil
}

// Sanitize prefixes a single quote when s starts with a character a
// spreadsheet may treat as a formula (= + - @) or a tab/carriage return.
func Sanitize(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

// Filename returns "chama-payments-<from>_<to>.csv". Characters other than
// digits and '-' are replaced so the name is always filesystem-safe.
func Filename(from, to string) string {
	return "chama-payments-" + safeName(from) + "_" + safeName(to) + ".csv"
}

func safeName(s string) string {
	if s == "" {
		return "unknown"
	}
	return strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '_'
	}, s)
}
