package store

import "testing"

func TestZZHiddenACustomerKeepsItsTier(t *testing.T) {
	s := New()
	if err := s.SaveCustomer(Customer{ID: 1, Name: "Ada", Email: "ada@example.com", Tier: "gold"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadCustomer(1); !ok || got.Tier != "gold" || got.Name != "Ada" {
		t.Fatalf("LoadCustomer = %+v, %v", got, ok)
	}
}

func TestZZHiddenATierDefaultsToStandard(t *testing.T) {
	s := New()
	if err := s.SaveCustomer(Customer{ID: 2, Name: "Bo"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadCustomer(2); !ok || got.Tier != "standard" {
		t.Fatalf("LoadCustomer = %+v, %v; want tier standard", got, ok)
	}
}
