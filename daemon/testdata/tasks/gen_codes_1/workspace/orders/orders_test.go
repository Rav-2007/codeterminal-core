package orders

import (
	"testing"
	"time"

	"example.com/shop/codes"
)

func TestCheckoutPaysAnOpenOrder(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	o := &Order{ID: "o1", Status: StatusOpen, CreatedAt: now.Add(-5 * time.Minute), Total: 1250}
	if err := Checkout(o, now); err != nil || o.Status != StatusPaid {
		t.Fatalf("Checkout = %v, status %s", err, o.Status)
	}
}

func TestCheckoutRefusesAnEmptyCart(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	o := &Order{ID: "o2", Status: StatusOpen, CreatedAt: now}
	if err := Checkout(o, now); !codes.Is(err, codes.CartEmpty) {
		t.Fatalf("Checkout = %v, want CART_EMPTY", err)
	}
}
