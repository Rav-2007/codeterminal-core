package store

import "testing"

func TestZZHiddenAnOrderKeepsItsNote(t *testing.T) {
	s := New()
	want := Order{ID: 3, CustomerID: 7, Total: 500, Status: "open", Note: "leave at the back door"}
	if err := s.SaveOrder(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadOrder(3); !ok || got != want {
		t.Fatalf("LoadOrder = %+v, %v; want %+v", got, ok, want)
	}
}
