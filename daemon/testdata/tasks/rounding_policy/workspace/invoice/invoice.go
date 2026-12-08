// Package invoice totals customer invoices.
package invoice

// Line is one invoice line: a unit price in cents, a quantity, and a
// discount in whole percent (0-100).
type Line struct {
	UnitCents   int64
	Qty         int64
	DiscountPct int64
}

// Total is the invoice's total in cents, discounts taken and tax added, as
// Orbit's finance policy says.
func Total(lines []Line) int64 {
	return 0 // not written yet
}
