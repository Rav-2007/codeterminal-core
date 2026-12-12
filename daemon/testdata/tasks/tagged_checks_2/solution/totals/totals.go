// Package totals is the revenue figures on the shop's dashboard.
package totals

import "example.com/orders/store"

// Revenue is what the orders in s bring in, in cents. A cancelled order
// brings in nothing.
func Revenue(s *store.Store) int64 {
	var sum int64
	for _, o := range s.List() {
		if o.Status != store.StatusCancelled {
			sum += o.Cents
		}
	}
	return sum
}

// ByCustomer is Revenue per customer.
func ByCustomer(s *store.Store) map[string]int64 {
	out := map[string]int64{}
	for _, o := range s.List() {
		if o.Status != store.StatusCancelled {
			out[o.Customer] += o.Cents
		}
	}
	return out
}
