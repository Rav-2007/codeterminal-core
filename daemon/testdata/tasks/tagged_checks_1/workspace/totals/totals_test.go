package totals

import (
	"testing"

	"example.com/orders/store"
)

func TestRevenue(t *testing.T) {
	s := store.New()
	s.Save(store.Order{ID: "o1", Customer: "ada", Cents: 500, Status: store.StatusPaid})
	s.Save(store.Order{ID: "o2", Customer: "bob", Cents: 700, Status: store.StatusPaid})
	if got := Revenue(s); got != 1200 {
		t.Errorf("Revenue = %d, want 1200", got)
	}
	if got := ByCustomer(s); got["ada"] != 500 || got["bob"] != 700 {
		t.Errorf("ByCustomer = %v", got)
	}
}
