// Package respond writes Orbit's API responses.
package respond

import (
	"encoding/json"
	"net/http"
)

// JSON writes v as a 200 JSON response.
func JSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// NotFound writes a 404.
func NotFound(w http.ResponseWriter) {
	http.Error(w, "not found", http.StatusNotFound)
}

// BadRequest writes a 400 with a reason.
func BadRequest(w http.ResponseWriter, why string) {
	http.Error(w, why, http.StatusBadRequest)
}
