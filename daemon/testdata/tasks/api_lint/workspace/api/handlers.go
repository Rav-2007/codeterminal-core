package api

import (
	"net/http"
	"sort"

	"example.com/shop/respond"
	"example.com/shop/store"
)

func listCustomers(w http.ResponseWriter, r *http.Request) {
	respond.JSON(w, store.Customers)
}

func listOrders(w http.ResponseWriter, r *http.Request) {
	orders := make([]store.Order, 0, len(store.Orders))
	for _, o := range store.Orders {
		orders = append(orders, o)
	}
	sort.Slice(orders, func(i, j int) bool { return orders[i].ID < orders[j].ID })
	respond.JSON(w, orders)
}
