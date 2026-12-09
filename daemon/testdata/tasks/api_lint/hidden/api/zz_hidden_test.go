package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHiddenOneOrderFollowsTheAPIRules(t *testing.T) {
	mux := http.NewServeMux()
	Routes(mux)
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code, rec.Body.String()
	}
	if code, body := get("/v1/orders/7"); code != 200 || !strings.Contains(body, `"total_cents":1299`) {
		t.Errorf("GET /v1/orders/7: %d %s", code, body)
	}
	for _, path := range []string{"/v1/orders/abc", "/v1/orders/999", "/v1/orders/-1", "/v1/orders/0"} {
		if code, _ := get(path); code != 404 {
			t.Errorf("GET %s: %d, want 404 (an id that does not parse or names no record is not found)", path, code)
		}
	}
}
