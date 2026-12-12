// Package httpapi holds the HTTP handlers shared by the root server (deployed
// on Vercel) and the local dev server.
package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"chama/pkg/daraja"
	"chama/pkg/store"
)

// MaxCallbackBytes caps the size of a Daraja callback body.
const MaxCallbackBytes = 64 << 10

// storeTimeout bounds each store call made while serving a request. A timeout
// produces the handler's normal internal-error response.
const storeTimeout = 8 * time.Second

// Daraja callback response bodies.
const (
	confirmSuccessBody  = `{"ResultCode":0,"ResultDesc":"Success"}`
	validateAcceptBody  = `{"ResultCode":"0","ResultDesc":"Accepted"}`
	invalidPayloadBody  = `{"ResultCode":1,"ResultDesc":"Invalid payload"}`
	internalErrorBody   = `{"ResultCode":1,"ResultDesc":"Internal error"}`
	callbackTokenParam  = "token"
	contentTypeJSON     = "application/json"
	headerContentType   = "Content-Type"
	headerAllow         = "Allow"
	headerCacheControl  = "Cache-Control"
	cacheControlNoStore = "no-store"
)

// Callbacks serves the Daraja C2B confirmation and validation callbacks.
type Callbacks struct {
	store        store.Store
	tokenDigest  [32]byte
	tokenSet     bool
	allowedCodes []string
	log          *slog.Logger
	timeout      time.Duration // per store call; storeTimeout outside tests
}

// NewCallbacks builds the callback handlers. pathToken is the secret that
// must appear in the `token` query parameter. A nil logger uses
// slog.Default().
func NewCallbacks(st store.Store, pathToken string, allowed []string, logger *slog.Logger) *Callbacks {
	if logger == nil {
		logger = slog.Default()
	}
	return &Callbacks{
		store:        st,
		tokenDigest:  sha256.Sum256([]byte(pathToken)),
		tokenSet:     pathToken != "",
		allowedCodes: append([]string(nil), allowed...),
		log:          logger,
		timeout:      storeTimeout,
	}
}

// Confirm handles the confirmation callback and stores the payment.
func (c *Callbacks) Confirm(w http.ResponseWriter, r *http.Request) {
	body, ok := c.preflight(w, r, "confirmation")
	if !ok {
		return
	}
	cb, err := daraja.Decode(bytes.NewReader(body), MaxCallbackBytes)
	if err != nil {
		c.log.Warn("c2b confirmation rejected", "reason", err.Error())
		writeJSON(w, c.log, http.StatusBadRequest, invalidPayloadBody)
		return
	}
	p, err := cb.ToPayment(c.allowedCodes)
	switch {
	case errors.Is(err, daraja.ErrShortcodeNotAllowed):
		// Acknowledge so Daraja stops retrying, but never store it.
		c.log.Warn("c2b confirmation for disallowed shortcode ignored", "short_code", cb.BusinessShortCode)
		writeJSON(w, c.log, http.StatusOK, confirmSuccessBody)
		return
	case err != nil:
		c.log.Warn("c2b confirmation rejected", "reason", err.Error())
		writeJSON(w, c.log, http.StatusBadRequest, invalidPayloadBody)
		return
	}

	raw, sanitized, err := daraja.StorageSafeJSON(body)
	switch {
	case errors.Is(err, daraja.ErrInvalidPayload):
		c.log.Warn("c2b confirmation rejected", "reason", "raw body not storable")
		writeJSON(w, c.log, http.StatusBadRequest, invalidPayloadBody)
		return
	case err != nil:
		c.log.Error("c2b confirmation raw body sanitise failed", "trans_id", p.TransID, "error", err.Error())
		writeJSON(w, c.log, http.StatusInternalServerError, internalErrorBody)
		return
	}
	if sanitized {
		c.log.Warn("c2b confirmation raw body sanitised for storage", "trans_id", p.TransID)
	}

	ctx, cancel := context.WithTimeout(r.Context(), c.timeout)
	defer cancel()
	inserted, err := c.store.InsertIfAbsent(ctx, p, raw)
	if err != nil {
		c.log.Error("c2b confirmation store failed", "trans_id", p.TransID, "error", err.Error())
		writeJSON(w, c.log, http.StatusInternalServerError, internalErrorBody)
		return
	}
	if inserted {
		c.log.Info("c2b payment stored", "trans_id", p.TransID, "amount_cents", p.AmountCents)
	} else {
		c.log.Info("c2b duplicate confirmation ignored", "trans_id", p.TransID)
	}
	writeJSON(w, c.log, http.StatusOK, confirmSuccessBody)
}

// Validate handles the validation callback. It performs the same transport
// checks as Confirm, always accepts, and never stores.
func (c *Callbacks) Validate(w http.ResponseWriter, r *http.Request) {
	body, ok := c.preflight(w, r, "validation")
	if !ok {
		return
	}
	if _, err := daraja.Decode(bytes.NewReader(body), MaxCallbackBytes); err != nil {
		// Rejecting here would block a customer's payment; log and accept.
		c.log.Warn("c2b validation payload malformed; accepting", "reason", err.Error())
	}
	writeJSON(w, c.log, http.StatusOK, validateAcceptBody)
}

// preflight enforces POST, the path token and the body size limit. It writes
// the error response itself and reports whether handling should continue.
func (c *Callbacks) preflight(w http.ResponseWriter, r *http.Request, kind string) ([]byte, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set(headerAllow, http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return nil, false
	}
	if !c.tokenMatches(r.URL.Query().Get(callbackTokenParam)) {
		c.log.Warn("c2b callback with bad token", "kind", kind)
		http.NotFound(w, r)
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxCallbackBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		reason := "read body failed"
		if errors.As(err, &tooLarge) {
			reason = "body too large"
		}
		c.log.Warn("c2b "+kind+" rejected", "reason", reason)
		writeJSON(w, c.log, http.StatusBadRequest, invalidPayloadBody)
		return nil, false
	}
	return body, true
}

func (c *Callbacks) tokenMatches(got string) bool {
	if !c.tokenSet {
		return false
	}
	d := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(d[:], c.tokenDigest[:]) == 1
}

// writeJSON writes a pre-encoded JSON body. A write failure means the client
// went away; it is logged at debug level since the response cannot change.
func writeJSON(w http.ResponseWriter, log *slog.Logger, status int, body string) {
	w.Header().Set(headerContentType, contentTypeJSON)
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		log.Debug("write response failed", "error", err.Error())
	}
}
