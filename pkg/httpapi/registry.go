package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"chama/pkg/members"
	"chama/pkg/payments"
	"chama/pkg/store"
)

// MaxMembers caps how many members (archived ones included) a chama may
// have.
const MaxMembers = 1000

// MaxContributionCents is the largest allowed monthly contribution
// (KES 100,000,000.00), matching the chamas_contribution_range check.
const MaxContributionCents int64 = 10_000_000_000

// Registry API error codes.
const (
	codeInvalidJSON     = "invalid_json"
	codeInvalidName     = "invalid_name"
	codeInvalidAmount   = "invalid_amount"
	codeInvalidID       = "invalid_id"
	codeInvalidTransID  = "invalid_trans_id"
	codeInvalidMember   = "invalid_member"
	codeChamaNotFound   = "chama_not_found"
	codeMemberNotFound  = "member_not_found"
	codePaymentNotFound = "payment_not_found"
	codeDuplicateName   = "duplicate_name"
	codeMemberLimit     = "member_limit"
	codeNotConfigured   = "not_configured"
	codeInternal        = "internal"
)

// Registry API error messages. None of them include request data.
const (
	msgInvalidJSON      = "invalid JSON body"
	msgChamaNotFound    = "chama not set up"
	msgMemberNotFound   = "member not found"
	msgPaymentNotFound  = "payment not found"
	msgInvalidMember    = "member does not exist"
	msgDuplicateName    = "an active member already has this name; set allow_duplicate_name to add anyway"
	msgInternal         = "internal error"
	msgInvalidAmount    = "monthly_contribution_cents must be an integer from 1 to 10000000000, or null"
	msgInvalidID        = "id must be a positive integer"
	msgInvalidMemberID  = "member_id must be a positive integer or null"
	msgNotConfigured    = "till short code not configured on the server"
	msgNameRequired     = "invalid name: name is required"
	msgPatchEmpty       = "name or archived is required"
	msgContribRequired  = "monthly_contribution_cents is required (null for none)"
	msgMemberIDRequired = "member_id is required (null to exclude the payment)"
)

// Registry serves the authenticated chama, member and payment link API.
type Registry struct {
	reg       store.Registry
	auth      BearerAuth
	shortCode string
	now       func() time.Time
	log       *slog.Logger
	timeout   time.Duration // per request, covering all store calls; storeTimeout outside tests
}

// NewRegistry builds the registry API. shortCode is recorded on the chama
// by PUT /api/chama; when empty that endpoint answers 503. now defaults to
// time.Now and a nil logger to slog.Default().
func NewRegistry(reg store.Registry, apiToken, shortCode string, now func() time.Time, logger *slog.Logger) *Registry {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Registry{
		reg:       reg,
		auth:      NewBearerAuth(apiToken, logger),
		shortCode: shortCode,
		now:       now,
		log:       logger,
		timeout:   storeTimeout,
	}
}

// ChamaJSON is the GET/PUT /api/chama response.
type ChamaJSON struct {
	ID                       int64  `json:"id"`
	Name                     string `json:"name"`
	ShortCode                string `json:"short_code"`
	MonthlyContributionCents *int64 `json:"monthly_contribution_cents"`
	CreatedAt                string `json:"created_at"` // RFC 3339 in EAT
}

// MemberJSON is one member in the registry API.
type MemberJSON struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Archived   bool    `json:"archived"`
	ArchivedAt *string `json:"archived_at"` // RFC 3339 in EAT, or null
	CreatedAt  string  `json:"created_at"`  // RFC 3339 in EAT
}

// MembersResponse is the GET /api/members response.
type MembersResponse struct {
	Members []MemberJSON `json:"members"`
}

// LinkJSON is the PUT /api/payments/{trans_id}/link response.
type LinkJSON struct {
	TransID  string `json:"trans_id"`
	MemberID *int64 `json:"member_id"`
	Match    string `json:"match"` // "linked" or "excluded"
}

type putChamaRequest struct {
	Name                     *string         `json:"name"`
	MonthlyContributionCents json.RawMessage `json:"monthly_contribution_cents"`
}

type createMemberRequest struct {
	Name               *string `json:"name"`
	AllowDuplicateName bool    `json:"allow_duplicate_name"`
}

type updateMemberRequest struct {
	Name               *string `json:"name"`
	Archived           *bool   `json:"archived"`
	AllowDuplicateName bool    `json:"allow_duplicate_name"`
}

type setLinkRequest struct {
	MemberID json.RawMessage `json:"member_id"`
}

// Chama handles GET /api/chama.
func (h *Registry) Chama(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodGet, h.getChama))(w, r)
}

// PutChama handles PUT /api/chama.
func (h *Registry) PutChama(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodPut, h.putChama))(w, r)
}

// Members handles GET /api/members?include_archived=true.
func (h *Registry) Members(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodGet, h.listMembers))(w, r)
}

// CreateMember handles POST /api/members.
func (h *Registry) CreateMember(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodPost, h.createMember))(w, r)
}

// UpdateMember handles PATCH /api/members/{id}.
func (h *Registry) UpdateMember(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodPatch, h.updateMember))(w, r)
}

// SetLink handles PUT /api/payments/{trans_id}/link.
func (h *Registry) SetLink(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodPut, h.setLink))(w, r)
}

// ClearLink handles DELETE /api/payments/{trans_id}/link.
func (h *Registry) ClearLink(w http.ResponseWriter, r *http.Request) {
	h.auth.Require(h.method(http.MethodDelete, h.clearLink))(w, r)
}

func (h *Registry) method(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set(headerAllow, method)
			w.Header().Set(headerCacheControl, cacheControlNoStore)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func (h *Registry) getChama(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		writeError(w, h.log, http.StatusNotFound, codeChamaNotFound, msgChamaNotFound)
		return
	case err != nil:
		h.internal(w, "get chama failed", err)
		return
	}
	h.writeValue(w, http.StatusOK, chamaJSON(ch))
}

func (h *Registry) putChama(w http.ResponseWriter, r *http.Request) {
	if h.shortCode == "" {
		h.log.Error("put chama refused: no till short code configured")
		writeError(w, h.log, http.StatusServiceUnavailable, codeNotConfigured, msgNotConfigured)
		return
	}
	var req putChamaRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgInvalidJSON)
		return
	}
	if req.Name == nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidName, msgNameRequired)
		return
	}
	name, err := members.NormalizeName(*req.Name)
	if err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidName, err.Error())
		return
	}
	if len(req.MonthlyContributionCents) == 0 {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgContribRequired)
		return
	}
	contribution, ok := parseNullableInt(req.MonthlyContributionCents, MaxContributionCents)
	if !ok {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidAmount, msgInvalidAmount)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, created, err := h.reg.UpsertChama(ctx, name, contribution, h.shortCode)
	if err != nil {
		h.internal(w, "upsert chama failed", err)
		return
	}
	h.log.Info("chama saved", "chama_id", ch.ID, "created", created)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	h.writeValue(w, status, chamaJSON(ch))
}

func (h *Registry) listMembers(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("include_archived") == "true"

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		h.writeValue(w, http.StatusOK, MembersResponse{Members: []MemberJSON{}})
		return
	case err != nil:
		h.internal(w, "get chama failed", err)
		return
	}
	list, err := h.reg.ListMembers(ctx, ch.ID)
	if err != nil {
		h.internal(w, "list members failed", err)
		return
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if a != b {
			return a < b
		}
		return list[i].ID < list[j].ID
	})
	resp := MembersResponse{Members: make([]MemberJSON, 0, len(list))}
	for _, m := range list {
		if m.ArchivedAt != nil && !includeArchived {
			continue
		}
		resp.Members = append(resp.Members, memberJSON(m))
	}
	h.writeValue(w, http.StatusOK, resp)
}

func (h *Registry) createMember(w http.ResponseWriter, r *http.Request) {
	var req createMemberRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgInvalidJSON)
		return
	}
	if req.Name == nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidName, msgNameRequired)
		return
	}
	name, err := members.NormalizeName(*req.Name)
	if err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidName, err.Error())
		return
	}
	key := members.MatchKey(name)

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		writeError(w, h.log, http.StatusConflict, codeChamaNotFound, msgChamaNotFound)
		return
	case err != nil:
		h.internal(w, "get chama failed", err)
		return
	}
	list, err := h.reg.ListMembers(ctx, ch.ID)
	if err != nil {
		h.internal(w, "list members failed", err)
		return
	}
	if len(list) >= MaxMembers {
		writeError(w, h.log, http.StatusUnprocessableEntity, codeMemberLimit,
			"a chama can have at most "+strconv.Itoa(MaxMembers)+" members, archived ones included")
		return
	}
	if !req.AllowDuplicateName && activeNameTaken(list, key, 0) {
		writeError(w, h.log, http.StatusConflict, codeDuplicateName, msgDuplicateName)
		return
	}
	m, err := h.reg.CreateMember(ctx, ch.ID, name, key)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		writeError(w, h.log, http.StatusConflict, codeChamaNotFound, msgChamaNotFound)
		return
	case err != nil:
		h.internal(w, "create member failed", err)
		return
	}
	h.log.Info("member created", "member_id", m.ID, "members", len(list)+1)
	h.writeValue(w, http.StatusCreated, memberJSON(m))
}

func (h *Registry) updateMember(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidID, msgInvalidID)
		return
	}
	var req updateMemberRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgInvalidJSON)
		return
	}
	if req.Name == nil && req.Archived == nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgPatchEmpty)
		return
	}
	patch := members.Patch{Archived: req.Archived, At: h.now()}
	if req.Name != nil {
		name, err := members.NormalizeName(*req.Name)
		if err != nil {
			writeError(w, h.log, http.StatusBadRequest, codeInvalidName, err.Error())
			return
		}
		patch.Name = &name
		patch.NameKey = members.MatchKey(name)
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		writeError(w, h.log, http.StatusNotFound, codeMemberNotFound, msgMemberNotFound)
		return
	case err != nil:
		h.internal(w, "get chama failed", err)
		return
	}
	if patch.Name != nil {
		list, err := h.reg.ListMembers(ctx, ch.ID)
		if err != nil {
			h.internal(w, "list members failed", err)
			return
		}
		if !containsMember(list, id) {
			writeError(w, h.log, http.StatusNotFound, codeMemberNotFound, msgMemberNotFound)
			return
		}
		if !req.AllowDuplicateName && activeNameTaken(list, patch.NameKey, id) {
			writeError(w, h.log, http.StatusConflict, codeDuplicateName, msgDuplicateName)
			return
		}
	}
	m, err := h.reg.UpdateMember(ctx, ch.ID, id, patch)
	switch {
	case errors.Is(err, store.ErrMemberNotFound):
		writeError(w, h.log, http.StatusNotFound, codeMemberNotFound, msgMemberNotFound)
		return
	case err != nil:
		h.internal(w, "update member failed", err)
		return
	}
	h.log.Info("member updated", "member_id", m.ID, "renamed", patch.Name != nil, "archived", m.ArchivedAt != nil)
	h.writeValue(w, http.StatusOK, memberJSON(m))
}

func (h *Registry) setLink(w http.ResponseWriter, r *http.Request) {
	transID := r.PathValue("trans_id")
	if err := payments.ValidateTransID(transID); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidTransID, err.Error())
		return
	}
	var req setLinkRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgInvalidJSON)
		return
	}
	if len(req.MemberID) == 0 {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidJSON, msgMemberIDRequired)
		return
	}
	memberID, ok := parseNullableInt(req.MemberID, 0)
	if !ok {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidID, msgInvalidMemberID)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	ch, err := h.reg.GetChama(ctx)
	switch {
	case errors.Is(err, store.ErrChamaNotFound):
		writeError(w, h.log, http.StatusConflict, codeChamaNotFound, msgChamaNotFound)
		return
	case err != nil:
		h.internal(w, "get chama failed", err)
		return
	}
	if memberID != nil {
		_, err := h.reg.GetMember(ctx, ch.ID, *memberID)
		switch {
		case errors.Is(err, store.ErrMemberNotFound):
			writeError(w, h.log, http.StatusUnprocessableEntity, codeInvalidMember, msgInvalidMember)
			return
		case err != nil:
			h.internal(w, "get member failed", err)
			return
		}
	}
	err = h.reg.SetLink(ctx, transID, memberID)
	switch {
	case errors.Is(err, store.ErrPaymentNotFound):
		writeError(w, h.log, http.StatusNotFound, codePaymentNotFound, msgPaymentNotFound)
		return
	case errors.Is(err, store.ErrMemberNotFound):
		writeError(w, h.log, http.StatusUnprocessableEntity, codeInvalidMember, msgInvalidMember)
		return
	case err != nil:
		h.internal(w, "set link failed", err)
		return
	}
	resp := LinkJSON{TransID: transID, MemberID: memberID, Match: string(members.StatusExcluded)}
	if memberID != nil {
		resp.Match = string(members.StatusLinked)
		h.log.Info("payment linked", "trans_id", transID, "member_id", *memberID)
	} else {
		h.log.Info("payment excluded", "trans_id", transID)
	}
	h.writeValue(w, http.StatusOK, resp)
}

func (h *Registry) clearLink(w http.ResponseWriter, r *http.Request) {
	transID := r.PathValue("trans_id")
	if err := payments.ValidateTransID(transID); err != nil {
		writeError(w, h.log, http.StatusBadRequest, codeInvalidTransID, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if err := h.reg.DeleteLink(ctx, transID); err != nil {
		h.internal(w, "delete link failed", err)
		return
	}
	h.log.Info("payment link cleared", "trans_id", transID)
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Registry) internal(w http.ResponseWriter, msg string, err error) {
	h.log.Error(msg, "error", err.Error())
	writeError(w, h.log, http.StatusInternalServerError, codeInternal, msgInternal)
}

func (h *Registry) writeValue(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		h.internal(w, "encode response failed", err)
		return
	}
	writeJSON(w, h.log, status, string(b))
}

func chamaJSON(c members.Chama) ChamaJSON {
	return ChamaJSON{
		ID:                       c.ID,
		Name:                     c.Name,
		ShortCode:                c.ShortCode,
		MonthlyContributionCents: c.ContributionCents,
		CreatedAt:                formatTime(c.CreatedAt),
	}
}

func memberJSON(m members.Member) MemberJSON {
	j := MemberJSON{ID: m.ID, Name: m.Name, Archived: m.ArchivedAt != nil, CreatedAt: formatTime(m.CreatedAt)}
	if m.ArchivedAt != nil {
		at := formatTime(*m.ArchivedAt)
		j.ArchivedAt = &at
	}
	return j
}

func formatTime(t time.Time) string {
	return t.In(payments.EAT).Format(time.RFC3339)
}

// activeNameTaken reports whether an active member other than self has
// nameKey.
func activeNameTaken(list []members.Member, nameKey string, self int64) bool {
	for _, m := range list {
		if m.ID != self && m.ArchivedAt == nil && m.NameKey == nameKey {
			return true
		}
	}
	return false
}

func containsMember(list []members.Member, id int64) bool {
	for _, m := range list {
		if m.ID == id {
			return true
		}
	}
	return false
}

// parseID parses a positive decimal int64 made of ASCII digits only.
func parseID(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// parseNullableInt parses a JSON null (nil) or a JSON integer > 0 and, when
// max > 0, <= max. Fractions, exponents, strings and booleans are rejected.
func parseNullableInt(raw json.RawMessage, max int64) (*int64, bool) {
	raw = bytes.TrimSpace(raw)
	if string(raw) == "null" {
		return nil, true
	}
	v, ok := parseID(string(raw))
	if !ok || (max > 0 && v > max) {
		return nil, false
	}
	return &v, true
}
