package api

import (
	"net/http"

	"chama/pkg/httpapi"
)

// Validate is the Daraja C2B validation callback function.
func Validate(w http.ResponseWriter, r *http.Request) {
	httpapi.Default().Validate(w, r)
}
