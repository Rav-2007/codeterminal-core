package orders

import (
	"testing"
	"time"

	"example.com/shop/codes"
)

func TestZZHiddenCheckoutRefusesAnExpiredOrder(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	o := &Order{ID: "late", Status: StatusOpen, CreatedAt: now.Add(-31 * time.Minute), Total: 900}
	err := Checkout(o, now)
	if !codes.Is(err, codes.OrderExpired) {
		t.Fatalf("Checkout of a 31-minute-old order = %v, want ORDER_EXPIRED", err)
	}
	if o.Status != StatusOpen {
		t.Errorf("an expired order became %s; it stays open", o.Status)
	}
}

func TestZZHiddenCheckoutStillPaysWithinTheWindow(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	o := &Order{ID: "ok", Status: StatusOpen, CreatedAt: now.Add(-29 * time.Minute), Total: 900}
	if err := Checkout(o, now); err != nil || o.Status != StatusPaid {
		t.Fatalf("Checkout of a 29-minute-old order = %v, status %s", err, o.Status)
	}
}
