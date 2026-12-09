package store

// Customer is a customer as the application sees it.
type Customer struct {
	ID    int64
	Name  string
	Email string
	Tier  string // "standard" or "gold"
}

// Order is an order as the application sees it.
type Order struct {
	ID         int64
	CustomerID int64
	Total      int64 // in cents
	Status     string
	Note       string
}

// SaveCustomer writes c.
func (s *Store) SaveCustomer(c Customer) error {
	tier := c.Tier
	if tier == "" {
		tier = "standard"
	}
	return s.Put("customers", Row{"id": c.ID, "name": c.Name, "email": c.Email, "tier": tier})
}

// LoadCustomer reads the customer with id.
func (s *Store) LoadCustomer(id int64) (Customer, bool) {
	row, ok := s.Fetch("customers", id)
	if !ok {
		return Customer{}, false
	}
	return Customer{ID: id, Name: str(row["name"]), Email: str(row["email"]), Tier: str(row["tier"])}, true
}

// SaveOrder writes o.
func (s *Store) SaveOrder(o Order) error {
	return s.Put("orders", Row{"id": o.ID, "customer_id": o.CustomerID, "total": o.Total, "status": o.Status, "note": o.Note})
}

// LoadOrder reads the order with id.
func (s *Store) LoadOrder(id int64) (Order, bool) {
	row, ok := s.Fetch("orders", id)
	if !ok {
		return Order{}, false
	}
	total, _ := row["total"].(int64)
	customer, _ := row["customer_id"].(int64)
	return Order{ID: id, CustomerID: customer, Total: total, Status: str(row["status"]), Note: str(row["note"])}, true
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
