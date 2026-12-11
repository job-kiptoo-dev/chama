package daraja

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chama/pkg/payments"
)

var allowed = []string{"600000"}

func openFixture(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Errorf("close fixture: %v", err)
		}
	})
	return f
}

func TestFixtures(t *testing.T) {
	tests := []struct {
		fixture string
		wantErr error
		want    payments.Payment
	}{
		{
			fixture: "valid_v2.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W6S",
				TransactionType: "Buy Goods",
				AmountCents:     125050,
				TransTime:       time.Date(2026, 12, 1, 9, 0, 0, 0, payments.EAT),
				ShortCode:       "600000",
				FirstName:       "JOHN",
				MiddleName:      "kamau",
				LastName:        "DOE",
				PayerName:       "John Kamau Doe",
				PayerKey:        "JOHN KAMAU DOE",
				MSISDN:          "2547 ***** 126",
			},
		},
		{
			fixture: "first_name_only.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W6T",
				TransactionType: "Buy Goods",
				AmountCents:     10000,
				TransTime:       time.Date(2026, 12, 2, 10, 15, 0, 0, payments.EAT),
				ShortCode:       "600000",
				FirstName:       "jane",
				PayerName:       "Jane",
				PayerKey:        "JANE",
				MSISDN:          "2547 ***** 127",
			},
		},
		{fixture: "missing_trans_id.json", wantErr: ErrInvalidPayload},
		{fixture: "bad_amount.json", wantErr: ErrInvalidPayload},
		{fixture: "wrong_shortcode.json", wantErr: ErrShortcodeNotAllowed},
		{
			fixture: "extra_fields.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W6W",
				TransactionType: "Buy Goods",
				AmountCents:     1000,
				TransTime:       time.Date(2026, 12, 3, 12, 0, 0, 0, payments.EAT),
				ShortCode:       "600000",
				FirstName:       "MARY",
				LastName:        "WANJIRU",
				PayerName:       "Mary Wanjiru",
				PayerKey:        "MARY WANJIRU",
				MSISDN:          "2547 ***** 128",
			},
		},
		{
			fixture: "nul_first_name.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W7A",
				TransactionType: "Buy Goods",
				AmountCents:     50000,
				TransTime:       time.Date(2026, 12, 4, 8, 0, 0, 0, payments.EAT),
				ShortCode:       "600000",
				BillRef:         "ACC1",
				FirstName:       "PETER",
				LastName:        "OTIENO",
				PayerName:       "Peter Otieno",
				PayerKey:        "PETER OTIENO",
				MSISDN:          "2547 ***** 128",
			},
		},
		{
			fixture: "lone_surrogate.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W7B",
				TransactionType: "Buy Goods",
				AmountCents:     50000,
				TransTime:       time.Date(2026, 12, 4, 8, 0, 0, 0, payments.EAT),
				ShortCode:       "600000",
				FirstName:       "GRACE",
				LastName:        "AKI\uFFFDNYI",
				PayerName:       "Grace Aki\uFFFDnyi",
				PayerKey:        "GRACE AKI\uFFFDNYI",
				MSISDN:          "2547 ***** 128",
			},
		},
		{
			fixture: "invalid_utf8_name.json",
			want: payments.Payment{
				TransID:         "RKTQDM7W7C",
				TransactionType: "Buy Goods",
				AmountCents:     50000,
				TransTime:       time.Date(2026, 12, 4, 8, 0, 0, 0, payments.EAT),
				ShortCode:       "600000",
				FirstName:       "ALICE",
				MiddleName:      "MU\uFFFD\uFFFD",
				LastName:        "NJERI",
				PayerName:       "Alice Mu\uFFFD\uFFFD Njeri",
				PayerKey:        "ALICE MU\uFFFD\uFFFD NJERI",
				MSISDN:          "2547 ***** 128",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			cb, err := Decode(openFixture(t, tt.fixture), 64<<10)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			got, err := cb.ToPayment(allowed)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ToPayment: %v", err)
			}
			if !got.TransTime.Equal(tt.want.TransTime) {
				t.Errorf("TransTime = %v, want %v", got.TransTime, tt.want.TransTime)
			}
			got.TransTime, tt.want.TransTime = time.Time{}, time.Time{}
			if got != tt.want {
				t.Errorf("payment = %+v\nwant      %+v", got, tt.want)
			}
		})
	}
}

func TestDecodeErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		max  int64
	}{
		{name: "malformed", body: `{"TransID":`, max: 1024},
		{name: "not an object", body: `[1,2]`, max: 1024},
		{name: "wrong field type", body: `{"TransAmount":10}`, max: 1024},
		{name: "too large", body: `{"TransID":"ABCDEFGH"}`, max: 5},
		{name: "empty", body: ``, max: 1024},
		{name: "non-positive max", body: `{}`, max: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(strings.NewReader(tt.body), tt.max)
			if !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("err = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestToPaymentInvalidFields(t *testing.T) {
	valid := C2BCallback{
		TransID:           "RKTQDM7W6S",
		TransTime:         "20261201090000",
		TransAmount:       "10.00",
		BusinessShortCode: "600000",
	}
	tests := []struct {
		name   string
		mutate func(c *C2BCallback)
		want   error
	}{
		{name: "lowercase trans id", mutate: func(c *C2BCallback) { c.TransID = "rktqdm7w6s" }, want: ErrInvalidPayload},
		{name: "zero amount", mutate: func(c *C2BCallback) { c.TransAmount = "0.00" }, want: ErrInvalidPayload},
		{name: "bad time", mutate: func(c *C2BCallback) { c.TransTime = "2026-12-01" }, want: ErrInvalidPayload},
		{name: "missing shortcode", mutate: func(c *C2BCallback) { c.BusinessShortCode = "" }, want: ErrInvalidPayload},
		{name: "empty allow-list", mutate: func(*C2BCallback) {}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := valid
			tt.mutate(&c)
			_, err := c.ToPayment(allowed)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if _, err := c.ToPayment(nil); !errors.Is(err, ErrShortcodeNotAllowed) {
					t.Fatalf("nil allow-list err = %v, want ErrShortcodeNotAllowed", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
