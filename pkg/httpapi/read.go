package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"chama/pkg/members"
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
	reg     store.Registry
	auth    BearerAuth
	now     func() time.Time
	log     *slog.Logger
	timeout time.Duration // per store call; storeTimeout outside tests
}

// NewRead builds the read API. Payments are matched to the members in reg.
// now defaults to time.Now and a nil logger to slog.Default().
func NewRead(st store.Store, reg store.Registry, apiToken string, now func() time.Time, logger *slog.Logger) *Read {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Read{store: st, reg: reg, auth: NewBearerAuth(apiToken, logger), now: now, log: logger, timeout: storeTimeout}
}

// PaymentsResponse is the GET /api/payments JSON contract. The member
// fields (after Payments) were added in T20; earlier fields are unchanged.
type PaymentsResponse struct {
	From       string             `json:"from"`
	To         string             `json:"to"`
	TotalCents int64              `json:"total_cents"`
	Count      int                `json:"count"`
	ByPayer    []PayerTotalJSON   `json:"by_payer"`
	Payments   []PaymentEntryJSON `json:"payments"`
	// UnmatchedTotalCents and UnmatchedCount cover ambiguous and unmatched
	// payments; excluded ones are in neither.
	UnmatchedTotalCents int64             `json:"unmatched_total_cents"`
	UnmatchedCount      int               `json:"unmatched_count"`
	ByMember            []MemberTotalJSON `json:"by_member"`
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

// MemberTotalJSON is one entry of PaymentsResponse.ByMember. ExpectedCents
// and BalanceCents are null unless the range is a calendar month, the
// chama has a monthly contribution and the member was active all month.
type MemberTotalJSON struct {
	MemberID      int64  `json:"member_id"`
	Name          string `json:"name"`
	Archived      bool   `json:"archived"`
	TotalCents    int64  `json:"total_cents"`
	Count         int    `json:"count"`
	ExpectedCents *int64 `json:"expected_cents"`
	BalanceCents  *int64 `json:"balance_cents"`
}

// PaymentEntryJSON is one entry of PaymentsResponse.Payments.
type PaymentEntryJSON struct {
	TransID     string `json:"trans_id"`
	Name        string `json:"name"`
	AmountCents int64  `json:"amount_cents"`
	TransTime   string `json:"trans_time"` // RFC 3339 in EAT
	ShortCode   string `json:"short_code"`
	// MemberID is null and MemberName "" unless Match is linked or auto.
	MemberID   *int64 `json:"member_id"`
	MemberName string `json:"member_name"`
	Match      string `json:"match"` // a members.Status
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

	var (
		ms           []members.Member
		links        map[string]members.Link
		contribution *int64
	)
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		// No chama set up yet: every payment is unmatched.
	case err != nil:
		h.log.Error("get chama failed", "error", err.Error())
		writeJSON(w, h.log, http.StatusInternalServerError, readInternalBody)
		return
	default:
		contribution = ch.ContributionCents
		if ms, err = h.reg.ListMembers(ctx, ch.ID); err != nil {
			h.log.Error("list members failed", "error", err.Error())
			writeJSON(w, h.log, http.StatusInternalServerError, readInternalBody)
			return
		}
		if links, err = h.reg.ListLinksRange(ctx, rng.Start, rng.End); err != nil {
			h.log.Error("list links failed", "error", err.Error())
			writeJSON(w, h.log, http.StatusInternalServerError, readInternalBody)
			return
		}
	}

	h.writeValue(w, http.StatusOK, BuildPaymentsResponse(rng, list, ms, links, contribution))
}

// BuildPaymentsResponse converts a range and its payments into the JSON
// contract, matching each payment to ms (honouring the manual links) and
// totalling per member. Slices are never nil so they encode as [].
func BuildPaymentsResponse(rng payments.Range, list []payments.Payment, ms []members.Member, links map[string]members.Link, contribution *int64) PaymentsResponse {
	asg := members.Assign(list, ms, links)
	led := members.BuildLedger(rng, list, asg, ms, contribution)
	names := make(map[int64]string, len(ms))
	for _, m := range ms {
		names[m.ID] = m.Name
	}
	sum := payments.Summarize(list)
	resp := PaymentsResponse{
		From:       rng.FromDate(),
		To:         rng.ToDate(),
		TotalCents: sum.TotalCents,
		Count:      sum.Count,
		ByPayer:    make([]PayerTotalJSON, 0, len(sum.ByPayer)),
		Payments:   make([]PaymentEntryJSON, 0, len(list)),

		UnmatchedTotalCents: led.UnmatchedCents,
		UnmatchedCount:      led.UnmatchedCount,
		ByMember:            make([]MemberTotalJSON, 0, len(led.ByMember)),
	}
	for _, pt := range sum.ByPayer {
		resp.ByPayer = append(resp.ByPayer, PayerTotalJSON{Name: pt.Name, TotalCents: pt.TotalCents, Count: pt.Count})
	}
	for _, mt := range led.ByMember {
		resp.ByMember = append(resp.ByMember, MemberTotalJSON{
			MemberID:      mt.MemberID,
			Name:          mt.Name,
			Archived:      mt.Archived,
			TotalCents:    mt.TotalCents,
			Count:         mt.Count,
			ExpectedCents: mt.ExpectedCents,
			BalanceCents:  mt.BalanceCents,
		})
	}
	for i, p := range list {
		e := PaymentEntryJSON{
			TransID:     p.TransID,
			Name:        p.PayerName,
			AmountCents: p.AmountCents,
			TransTime:   p.TransTime.In(payments.EAT).Format(time.RFC3339),
			ShortCode:   p.ShortCode,
			Match:       string(asg[i].Status),
		}
		if id := asg[i].MemberID; id != nil {
			if name, ok := names[*id]; ok {
				e.MemberID = id
				e.MemberName = name
			} else {
				// Unknown member (cannot happen with the FKs): report it the
				// way BuildLedger counts it.
				e.Match = string(members.StatusUnmatched)
			}
		}
		resp.Payments = append(resp.Payments, e)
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
