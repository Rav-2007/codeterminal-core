// Package retry decides when Orbit's HTTP clients send a request again.
package retry

import (
	"net/http"
	"time"
)

// ShouldRetry reports whether a request that got status on attempt (the
// first attempt is 1) may be sent again, as Orbit's HTTP retry standard says.
func ShouldRetry(method string, status, attempt int, h http.Header) bool {
	if attempt >= 4 {
		return false
	}
	switch status {
	case 429, 502, 503, 504:
	default:
		return false
	}
	switch method {
	case "POST", "PATCH":
		return h.Get("Idempotency-Key") != ""
	}
	return true
}

// Backoff is how long to wait after attempt n (from 1) failed, before the
// next one, as Orbit's HTTP retry standard says.
func Backoff(n int) time.Duration {
	d := 250 * time.Millisecond
	for i := 1; i < n && d < 5*time.Second; i++ {
		d *= 3
	}
	return min(d, 5*time.Second)
}
