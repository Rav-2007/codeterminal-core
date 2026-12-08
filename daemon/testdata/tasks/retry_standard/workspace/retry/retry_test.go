package retry

import "testing"

func TestASuccessIsNotRetried(t *testing.T) {
	if ShouldRetry("GET", 200, 1, nil) {
		t.Error("a 200 was retried")
	}
}
