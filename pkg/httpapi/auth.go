package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
)

const (
	headerAuthorization   = "Authorization"
	headerWWWAuthenticate = "WWW-Authenticate"
	bearerPrefix          = "bearer "
	unauthorizedBody      = `{"error":"unauthorized"}`
)

// BearerAuth checks `Authorization: Bearer <token>` against a configured
// token by comparing SHA-256 digests in constant time.
type BearerAuth struct {
	digest [32]byte
	set    bool
	log    *slog.Logger
}

// NewBearerAuth returns an authenticator for token. An empty token rejects
// every request. A nil logger uses slog.Default().
func NewBearerAuth(token string, logger *slog.Logger) BearerAuth {
	if logger == nil {
		logger = slog.Default()
	}
	return BearerAuth{digest: sha256.Sum256([]byte(token)), set: token != "", log: logger}
}

// Allowed reports whether r carries the expected bearer token.
func (a BearerAuth) Allowed(r *http.Request) bool {
	if !a.set {
		return false
	}
	h := r.Header.Get(headerAuthorization)
	if len(h) < len(bearerPrefix) || !strings.EqualFold(h[:len(bearerPrefix)], bearerPrefix) {
		return false
	}
	got := strings.TrimSpace(h[len(bearerPrefix):])
	if got == "" {
		return false
	}
	d := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(d[:], a.digest[:]) == 1
}

// Require wraps next so that unauthenticated requests get 401 with a
// `WWW-Authenticate: Bearer` header.
func (a BearerAuth) Require(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.Allowed(r) {
			w.Header().Set(headerWWWAuthenticate, "Bearer")
			writeJSON(w, a.log, http.StatusUnauthorized, unauthorizedBody)
			return
		}
		next(w, r)
	}
}
