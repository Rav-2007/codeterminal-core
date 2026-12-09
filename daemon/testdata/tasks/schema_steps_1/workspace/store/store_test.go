package store

import "testing"

func TestOrdersRoundTrip(t *testing.T) {
	s := New()
	want := Order{ID: 1, CustomerID: 7, Total: 1999, Status: "open"}
	if err := s.SaveOrder(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadOrder(1); !ok || got != want {
		t.Fatalf("LoadOrder = %+v, %v", got, ok)
	}
}

func TestCustomersRoundTrip(t *testing.T) {
	s := New()
	want := Customer{ID: 7, Name: "Ada", Email: "ada@example.com"}
	if err := s.SaveCustomer(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadCustomer(7); !ok || got.Name != want.Name || got.Email != want.Email {
		t.Fatalf("LoadCustomer = %+v, %v", got, ok)
	}
}

func TestPutRefusesAnUnknownColumn(t *testing.T) {
	if err := New().Put("orders", Row{"id": int64(1), "colour": "red"}); err == nil {
		t.Fatal("Put accepted a column the schema does not have")
	}
}
