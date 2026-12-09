// Package invoice totals what a customer owes.
package invoice

import "example.com/ledger/money"

// Line is one line of an invoice.
type Line struct {
	Desc string
	Qty  int64
	Unit money.Cents
}

// Subtotal is the lines before tax.
func Subtotal(lines []Line) money.Cents {
	var sub money.Cents
	for _, l := range lines {
		sub += l.Unit.Times(l.Qty)
	}
	return sub
}

// Total is the lines plus tax at taxBP basis points (825 is 8.25%).
func Total(lines []Line, taxBP int64) money.Cents {
	sub := float64(Subtotal(lines))
	tax := sub * float64(taxBP) / 10000
	return money.Cents(sub + tax)
}
