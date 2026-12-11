// Package daraja contains Safaricom Daraja C2B types and helpers.
package daraja

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"chama/pkg/payments"
)

var (
	// ErrInvalidPayload means the callback body is malformed or has invalid
	// fields. Wrapped errors carry the reason, never the payload.
	ErrInvalidPayload = errors.New("invalid C2B payload")
	// ErrShortcodeNotAllowed means the callback is for a shortcode that is not
	// in the allow-list.
	ErrShortcodeNotAllowed = errors.New("C2B shortcode not allowed")
)

var digitsRe = regexp.MustCompile(`^[0-9]+$`)

// C2BCallback is the body Daraja POSTs to the validation and confirmation
// URLs. All fields are strings on the wire.
type C2BCallback struct {
	TransactionType   string `json:"TransactionType"`
	TransID           string `json:"TransID"`
	TransTime         string `json:"TransTime"`
	TransAmount       string `json:"TransAmount"`
	BusinessShortCode string `json:"BusinessShortCode"`
	BillRefNumber     string `json:"BillRefNumber"`
	InvoiceNumber     string `json:"InvoiceNumber"`
	OrgAccountBalance string `json:"OrgAccountBalance"`
	ThirdPartyTransID string `json:"ThirdPartyTransID"`
	MSISDN            string `json:"MSISDN"`
	FirstName         string `json:"FirstName"`
	MiddleName        string `json:"MiddleName"`
	LastName          string `json:"LastName"`
}

// Decode reads one JSON callback from r, reading at most maxBytes. Unknown
// fields are allowed. Any failure wraps ErrInvalidPayload.
func Decode(r io.Reader, maxBytes int64) (C2BCallback, error) {
	if maxBytes <= 0 {
		return C2BCallback{}, fmt.Errorf("%w: maxBytes must be positive", ErrInvalidPayload)
	}
	body, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return C2BCallback{}, fmt.Errorf("%w: read body: %v", ErrInvalidPayload, err)
	}
	if int64(len(body)) > maxBytes {
		return C2BCallback{}, fmt.Errorf("%w: body exceeds %d bytes", ErrInvalidPayload, maxBytes)
	}
	var cb C2BCallback
	if err := json.Unmarshal(body, &cb); err != nil {
		return C2BCallback{}, fmt.Errorf("%w: malformed JSON", ErrInvalidPayload)
	}
	return cb, nil
}

// ToPayment validates the callback and converts it to a Payment. Free-text
// fields are passed through CleanText. Payload
// problems wrap ErrInvalidPayload; a valid payload for a shortcode not in
// allowed wraps ErrShortcodeNotAllowed.
func (c C2BCallback) ToPayment(allowed []string) (payments.Payment, error) {
	transID := strings.TrimSpace(c.TransID)
	if err := payments.ValidateTransID(transID); err != nil {
		return payments.Payment{}, fmt.Errorf("%w: TransID: %v", ErrInvalidPayload, err)
	}
	amount, err := payments.ParseAmount(c.TransAmount)
	if err != nil {
		return payments.Payment{}, fmt.Errorf("%w: TransAmount: %v", ErrInvalidPayload, err)
	}
	when, err := payments.ParseTransTime(c.TransTime)
	if err != nil {
		return payments.Payment{}, fmt.Errorf("%w: TransTime: %v", ErrInvalidPayload, err)
	}
	shortCode := strings.TrimSpace(c.BusinessShortCode)
	if !digitsRe.MatchString(shortCode) {
		return payments.Payment{}, fmt.Errorf("%w: BusinessShortCode must be digits", ErrInvalidPayload)
	}
	if !slices.Contains(allowed, shortCode) {
		return payments.Payment{}, ErrShortcodeNotAllowed
	}

	// Free-text fields go into Postgres text columns; see CleanText.
	first := strings.TrimSpace(CleanText(c.FirstName))
	middle := strings.TrimSpace(CleanText(c.MiddleName))
	last := strings.TrimSpace(CleanText(c.LastName))
	name, key := payments.NormalizeName(first, middle, last)
	return payments.Payment{
		TransID:         transID,
		TransactionType: strings.TrimSpace(CleanText(c.TransactionType)),
		AmountCents:     amount,
		TransTime:       when,
		ShortCode:       shortCode,
		BillRef:         strings.TrimSpace(CleanText(c.BillRefNumber)),
		FirstName:       first,
		MiddleName:      middle,
		LastName:        last,
		PayerName:       name,
		PayerKey:        key,
		MSISDN:          strings.TrimSpace(CleanText(c.MSISDN)),
	}, nil
}
