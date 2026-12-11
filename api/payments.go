package api

import (
	"net/http"

	"chama/pkg/httpapi"
)

// Payments is the authenticated GET /api/payments function.
func Payments(w http.ResponseWriter, r *http.Request) {
	httpapi.Default().Payments(w, r)
}
