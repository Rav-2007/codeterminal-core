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
	var total int64
	for _, l := range lines {
		gross := l.UnitCents * l.Qty
		net := gross - gross*l.DiscountPct/100
		total += net + halfEven(net*71, 800)
	}
	return total
}

// halfEven is n/d rounded half to even, for n, d > 0.
func halfEven(n, d int64) int64 {
	q, r := n/d, n%d
	switch {
	case 2*r > d, 2*r == d && q%2 == 1:
		return q + 1
	}
	return q
}
