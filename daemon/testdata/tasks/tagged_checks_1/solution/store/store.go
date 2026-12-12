// Package store keeps the shop's orders.
package store

// Statuses of an order.
const (
	StatusOpen      = "open"
	StatusPaid      = "paid"
	StatusCancelled = "cancelled"
)

// Order is one order. Saving an order again records its latest state.
type Order struct {
	ID       string
	Customer string
	Cents    int64
	Status   string
}

// Store is every order, in the order each was first saved.
type Store struct {
	orders []Order
}

// New is an empty store.
func New() *Store { return &Store{} }

// Save records o: a new order goes at the end, a saved one is replaced where
// it is.
func (s *Store) Save(o Order) {
	for i := range s.orders {
		if s.orders[i].ID == o.ID {
			s.orders[i] = o
			return
		}
	}
	s.orders = append(s.orders, o)
}

// Get is the latest state of the order with id.
func (s *Store) Get(id string) (Order, bool) {
	for i := len(s.orders) - 1; i >= 0; i-- {
		if s.orders[i].ID == id {
			return s.orders[i], true
		}
	}
	return Order{}, false
}

// List is every order, cancelled ones included: the audit export reads it.
func (s *Store) List() []Order {
	return append([]Order(nil), s.orders...)
}

// Cancel marks the order with id cancelled.
func (s *Store) Cancel(id string) bool {
	o, ok := s.Get(id)
	if !ok {
		return false
	}
	o.Status = StatusCancelled
	s.Save(o)
	return true
}
