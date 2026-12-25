// Package httpapi defines the JSON wire conventions shared by Gymbag's HTTP handlers.
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

// VerificationLimit is the maximum request size in bytes for browser proofs.
const VerificationLimit = 8192

// IsJSON accepts a single application/json media type with optional parameters.
func IsJSON(h http.Header) bool {
	values := h.Values("Content-Type")
	if len(values) != 1 {
		return false
	}
	media, _, err := mime.ParseMediaType(values[0])
	return err == nil && media == "application/json"
}

// Decode reads exactly one non-null JSON value, rejecting unknown fields.
// It returns an HTTP status and an error suitable for a client response.
func Decode(body io.Reader, limit int64, dst any) (int, error) {
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return http.StatusBadRequest, errors.New("unable to read request body")
	}
	if int64(len(raw)) > limit {
		return http.StatusRequestEntityTooLarge, errors.New("request body too large")
	}
	if !json.Valid(raw) || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return http.StatusBadRequest, errors.New("expected one non-null JSON value")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return http.StatusUnprocessableEntity, err
	}
	return http.StatusOK, nil
}

// Write sends a JSON response that must not be cached.
func Write(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// Error returns a stable code and human-readable message. Browser verifiers
// also use the top-level ok flag to distinguish success from rejection.
func Error(w http.ResponseWriter, status int, code, message string) {
	Write(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": message},
	})
}
