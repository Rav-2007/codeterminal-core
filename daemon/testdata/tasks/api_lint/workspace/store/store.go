// Package store is the shop's data, in memory.
package store

// Order is one order.
type Order struct {
	ID    int64 `json:"id"`
	Total int64 `json:"total_cents"`
}

// Customer is one customer.
type Customer struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Orders is every order, by id.
var Orders = map[int64]Order{7: {ID: 7, Total: 1299}, 8: {ID: 8, Total: 500}}

// Customers is every customer.
var Customers = []Customer{{ID: 1, Name: "Ada"}, {ID: 2, Name: "Lin"}}
