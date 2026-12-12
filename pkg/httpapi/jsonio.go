package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// MaxJSONBodyBytes caps the size of a registry API request body.
const MaxJSONBodyBytes = 4 << 10

// errorBody is the registry API error object: a human message plus a stable
// machine code.
type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// decodeBody decodes exactly one JSON value from r's body into dst. It
// rejects bodies over MaxJSONBodyBytes, unknown fields and trailing data.
// The error never contains the body.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errors.New("httpapi: body too large")
		}
		return fmt.Errorf("httpapi: decode body: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("httpapi: trailing data after JSON body")
	}
	return nil
}

// writeError writes {"error": msg, "code": code} with status.
func writeError(w http.ResponseWriter, log *slog.Logger, status int, code, msg string) {
	b, err := json.Marshal(errorBody{Error: msg, Code: code})
	if err != nil {
		log.Error("encode error response failed", "error", err.Error())
		writeJSON(w, log, http.StatusInternalServerError, readInternalBody)
		return
	}
	writeJSON(w, log, status, string(b))
}
