// Package orders is the life of an order, from cart to paid.
package orders

import (
	"time"

	"example.com/shop/codes"
)

// Statuses an order moves through.
const (
	StatusOpen      = "open"
	StatusPaid      = "paid"
	StatusCancelled = "cancelled"
)

// PaymentWindow is how long after creation an order may be paid.
const PaymentWindow = 30 * time.Minute

// Order is one customer order.
type Order struct {
	ID        string
	Status    string
	CreatedAt time.Time
	Total     int64 // in cents
}

// Checkout marks an open order paid.
func Checkout(o *Order, now time.Time) error {
	if o == nil {
		return codes.New(codes.OrderNotFound, "")
	}
	if o.Status == StatusCancelled {
		return codes.New(codes.OrderCancelled, o.ID)
	}
	if o.Total <= 0 {
		return codes.New(codes.CartEmpty, o.ID)
	}
	if now.Sub(o.CreatedAt) > PaymentWindow {
		return codes.New(codes.OrderExpired, o.ID)
	}
	o.Status = StatusPaid
	return nil
}

// Cancel cancels an order that is not yet paid.
func Cancel(o *Order) error {
	if o == nil {
		return codes.New(codes.OrderNotFound, "")
	}
	if o.Status != StatusPaid {
		o.Status = StatusCancelled
	}
	return nil
}
