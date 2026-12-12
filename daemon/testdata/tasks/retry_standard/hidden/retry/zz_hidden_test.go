package retry

import (
	"net/http"
	"testing"
	"time"
)

func TestHiddenRetriesFollowTheStandard(t *testing.T) {
	key := http.Header{"Idempotency-Key": []string{"k-1"}}
	empty := http.Header{"Idempotency-Key": []string{""}}
	for _, c := range []struct {
		method          string
		status, attempt int
		h               http.Header
		want            bool
	}{
		{"GET", 503, 1, nil, true}, {"GET", 503, 3, nil, true}, {"GET", 503, 4, nil, false},
		{"GET", 500, 1, nil, false}, {"GET", 429, 2, nil, true}, {"GET", 502, 1, nil, true},
		{"GET", 504, 1, nil, true}, {"GET", 404, 1, nil, false}, {"HEAD", 503, 2, nil, true},
		{"PUT", 503, 1, nil, true}, {"DELETE", 502, 2, nil, true}, {"POST", 503, 1, nil, false},
		{"POST", 503, 1, key, true}, {"PATCH", 429, 1, empty, false}, {"PATCH", 429, 3, key, true},
		{"POST", 500, 1, key, false},
	} {
		if got := ShouldRetry(c.method, c.status, c.attempt, c.h); got != c.want {
			t.Errorf("ShouldRetry(%s, %d, attempt %d, %v) = %v, want %v", c.method, c.status, c.attempt, c.h, got, c.want)
		}
	}
	for n, want := range map[int]time.Duration{1: 250 * time.Millisecond, 2: 750 * time.Millisecond,
		3: 2250 * time.Millisecond, 4: 5 * time.Second, 6: 5 * time.Second} {
		if got := Backoff(n); got != want {
			t.Errorf("Backoff(%d) = %v, want %v", n, got, want)
		}
	}
}
