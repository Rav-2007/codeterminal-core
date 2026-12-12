package totals

import (
	"testing"

	"example.com/orders/store"
)

func TestZZHiddenCancelledOrdersDoNotCount(t *testing.T) {
	s := store.New()
	s.Save(store.Order{ID: "o1", Customer: "ada", Cents: 500, Status: store.StatusPaid})
	s.Save(store.Order{ID: "o2", Customer: "bob", Cents: 700, Status: store.StatusPaid})
	s.Save(store.Order{ID: "o3", Customer: "ada", Cents: 900, Status: store.StatusOpen})
	s.Cancel("o2")
	s.Cancel("o3")
	if got := Revenue(s); got != 500 {
		t.Errorf("Revenue = %d, want 500", got)
	}
	if got := ByCustomer(s); got["ada"] != 500 || got["bob"] != 0 {
		t.Errorf("ByCustomer = %v, want ada 500 and bob nothing", got)
	}
}
