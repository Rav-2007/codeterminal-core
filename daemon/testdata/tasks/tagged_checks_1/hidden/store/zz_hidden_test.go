package store

import "testing"

func TestZZHiddenAnOrderSavedTwiceIsListedOnce(t *testing.T) {
	s := New()
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusOpen})
	s.Save(Order{ID: "o2", Customer: "bob", Cents: 700, Status: StatusOpen})
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusPaid})
	s.Cancel("o2")
	l := s.List()
	if len(l) != 2 || l[0].ID != "o1" || l[1].ID != "o2" {
		t.Fatalf("List = %+v; want o1 then o2, once each", l)
	}
	if l[0].Status != StatusPaid || l[1].Status != StatusCancelled {
		t.Errorf("List = %+v; want each at its latest state", l)
	}
	if o, ok := s.Get("o1"); !ok || o.Status != StatusPaid {
		t.Errorf("Get = %+v, %v; want the paid order", o, ok)
	}
}
