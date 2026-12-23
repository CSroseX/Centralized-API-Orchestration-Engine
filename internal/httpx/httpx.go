// Package httpx has small helpers for JSON responses.
package httpx

import (
	"encoding/json"
	"net/http"
)

// StatusClientClosedRequest is nginx's code for "the client left first". The
// client never sees it, but it keeps these out of the error metrics.
const StatusClientClosedRequest = 499

// JSON writes v with the given status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// Error writes a JSON error. The code is stable and meant for programs, the
// message is meant for people.
func Error(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]string{"error": code, "message": message})
}
