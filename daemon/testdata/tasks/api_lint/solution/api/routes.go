// Package api is the shop's HTTP API.
package api

import "net/http"

// Routes registers every handler.
func Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/customers", listCustomers)
	mux.HandleFunc("GET /v1/orders", listOrders)
	mux.HandleFunc("GET /v1/orders/{id}", getOrder)
}
