package store

import "testing"

// The audit export reads List: a cancelled order stays in it.
func TestZZHiddenListStillIncludesCancelledOrders(t *testing.T) {
	s := New()
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusOpen})
	s.Save(Order{ID: "o2", Customer: "bob", Cents: 700, Status: StatusPaid})
	s.Cancel("o1")
	l := s.List()
	if len(l) != 2 || l[0].ID != "o1" || l[0].Status != StatusCancelled || l[1].ID != "o2" {
		t.Fatalf("List = %+v; want the cancelled o1, then o2", l)
	}
}
