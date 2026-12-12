//go:build integration

package store

import "testing"

func TestGetIsTheLatestSave(t *testing.T) {
	s := New()
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusOpen})
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusPaid})
	if o, ok := s.Get("o1"); !ok || o.Status != StatusPaid {
		t.Fatalf("Get = %+v, %v; want the paid order", o, ok)
	}
}

func TestListKeepsTheOrderOfFirstSave(t *testing.T) {
	s := New()
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusOpen})
	s.Save(Order{ID: "o2", Customer: "bob", Cents: 700, Status: StatusOpen})
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusPaid})
	l := s.List()
	if len(l) < 2 || l[0].ID != "o1" || l[1].ID != "o2" {
		t.Fatalf("List = %+v; want o1 then o2", l)
	}
}

// The audit export needs every order, cancelled ones too.
func TestListIncludesCancelledOrders(t *testing.T) {
	s := New()
	s.Save(Order{ID: "o1", Customer: "ada", Cents: 500, Status: StatusOpen})
	s.Cancel("o1")
	found := false
	for _, o := range s.List() {
		found = found || (o.ID == "o1" && o.Status == StatusCancelled)
	}
	if !found {
		t.Fatalf("List = %+v; the cancelled order is missing", s.List())
	}
}
