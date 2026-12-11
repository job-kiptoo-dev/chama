package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"chama/pkg/payments"
	"chama/pkg/store"
)

// MaxPaymentsPerResponse caps how many payments one response may contain.
const MaxPaymentsPerResponse = 5000

const (
	rangeTooLargeBody = `{"error":"range too large; narrow the filter"}`
	readInternalBody  = `{"error":"internal error"}`
)

// Read serves the authenticated read API.
type Read struct {
	store   store.Store
	auth    BearerAuth
	now     func() time.Time
	log     *slog.Logger
	timeout time.Duration // per store call; storeTimeout outside tests
}

// NewRead builds the read API. now defaults to time.Now and a nil logger to
// slog.Default().
func NewRead(st store.Store, apiToken string, now func() time.Time, logger *slog.Logger) *Read {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Read{store: st, auth: NewBearerAuth(apiToken, logger), now: now, log: logger, timeout: storeTimeout}
}

// PaymentsResponse is the GET /api/payments JSON contract.
type PaymentsResponse struct {
	From       string             `json:"from"`
	To         string             `json:"to"`
	TotalCents int64              `json:"total_cents"`
	Count      int                `json:"count"`
	ByPayer    []PayerTotalJSON   `json:"by_payer"`
	Payments   []PaymentEntryJSON `json:"payments"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// PayerTotalJSON is one entry of PaymentsResponse.ByPayer.
type PayerTotalJSON struct {
	Name       string `json:"name"`
	TotalCents int64  `json:"total_cents"`
	Count      int    `json:"count"`
}

// PaymentEntryJSON is one entry of PaymentsResponse.Payments.
type PaymentEntryJSON struct {
	TransID     string `json:"trans_id"`
	Name        string `json:"name"`
	AmountCents int64  `json:"amount_cents"`
	TransTime   string `json:"trans_time"` // RFC 3339 in EAT
	ShortCode   string `json:"short_code"`
}

// Payments handles GET /api/payments?from=&to= or ?month=. It requires the
// bearer token.
func (h *Read) Payments(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.payments)(w, r)
}

func (h *Read) payments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set(headerAllow, http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	rng, err := payments.ParseRange(q.Get("from"), q.Get("to"), q.Get("month"), h.now())
	if err != nil {
		h.writeValue(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	list, err := h.store.ListRange(ctx, rng.Start, rng.End, MaxPaymentsPerResponse+1)
	if err != nil {
		h.log.Error("list payments failed", "error", err.Error())
		writeJSON(w, h.log, http.StatusInternalServerError, readInternalBody)
		return
	}
	if len(list) > MaxPaymentsPerResponse {
		writeJSON(w, h.log, http.StatusUnprocessableEntity, rangeTooLargeBody)
		return
	}

	h.writeValue(w, http.StatusOK, BuildPaymentsResponse(rng, list))
}

// BuildPaymentsResponse converts a range and its payments into the JSON
// contract. Slices are never nil so they encode as [].
func BuildPaymentsResponse(rng payments.Range, list []payments.Payment) PaymentsResponse {
	sum := payments.Summarize(list)
	resp := PaymentsResponse{
		From:       rng.FromDate(),
		To:         rng.ToDate(),
		TotalCents: sum.TotalCents,
		Count:      sum.Count,
		ByPayer:    make([]PayerTotalJSON, 0, len(sum.ByPayer)),
		Payments:   make([]PaymentEntryJSON, 0, len(list)),
	}
	for _, pt := range sum.ByPayer {
		resp.ByPayer = append(resp.ByPayer, PayerTotalJSON{Name: pt.Name, TotalCents: pt.TotalCents, Count: pt.Count})
	}
	for _, p := range list {
		resp.Payments = append(resp.Payments, PaymentEntryJSON{
			TransID:     p.TransID,
			Name:        p.PayerName,
			AmountCents: p.AmountCents,
			TransTime:   p.TransTime.In(payments.EAT).Format(time.RFC3339),
			ShortCode:   p.ShortCode,
		})
	}
	return resp
}

func (h *Read) writeValue(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		h.log.Error("encode response failed", "error", err.Error())
		writeJSON(w, h.log, http.StatusInternalServerError, readInternalBody)
		return
	}
	writeJSON(w, h.log, status, string(b))
}
