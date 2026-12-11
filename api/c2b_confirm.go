// Package api holds the Vercel Go function entrypoints. Each file exports
// one thin http.HandlerFunc; all logic lives in chama/pkg.
package api

import (
	"net/http"

	"chama/pkg/httpapi"
)

// Confirm is the Daraja C2B confirmation callback function.
func Confirm(w http.ResponseWriter, r *http.Request) {
	httpapi.Default().Confirm(w, r)
}
