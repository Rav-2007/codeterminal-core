package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTheOrdersAreListed(t *testing.T) {
	mux := http.NewServeMux()
	Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/orders", nil))
	if rec.Code != 200 {
		t.Errorf("GET /v1/orders: %d", rec.Code)
	}
}
