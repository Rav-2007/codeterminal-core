// Package retry decides when Orbit's HTTP clients send a request again.
package retry

import (
	"net/http"
	"time"
)

// ShouldRetry reports whether a request that got status on attempt (the
// first attempt is 1) may be sent again, as Orbit's HTTP retry standard says.
func ShouldRetry(method string, status, attempt int, h http.Header) bool {
	return false // not written yet
}

// Backoff is how long to wait after attempt n (from 1) failed, before the
// next one, as Orbit's HTTP retry standard says.
func Backoff(n int) time.Duration {
	return 0 // not written yet
}
