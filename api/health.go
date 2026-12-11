package api

import (
	"net/http"

	"chama/pkg/httpapi"
)

// Health reports liveness without touching the database.
func Health(w http.ResponseWriter, r *http.Request) {
	httpapi.Health(w, r)
}
