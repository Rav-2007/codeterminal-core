package render

import (
	"strings"
	"testing"
	"time"
)

func TestZZHiddenAmountsCarryTheirSymbol(t *testing.T) {
	d := time.Date(2026, 7, 4, 0, 0, 0, 0, time.UTC)
	inv := InvoiceText(Invoice{Number: "X1", Date: d, Customer: "C", Currency: "USD", Lines: []Line{{"A", 2, 350}}})
	if !strings.Contains(inv, "Total due: $7.00\n") {
		t.Errorf("the invoice's total is not $7.00:\n%s", inv)
	}
	for _, c := range []struct {
		cur   string
		cents int64
		want  string
	}{{"EUR", 1250, "Amount: €12.50 by card"}, {"GBP", 32050, "Amount: £320.50 by card"}, {"EUR", -899, "Amount: -€8.99 by card"}} {
		rcp := ReceiptText(Receipt{Number: "X2", Paid: d, Customer: "C", Currency: c.cur, AmountCents: c.cents, Method: "card"})
		if !strings.Contains(rcp, c.want+"\n") {
			t.Errorf("want %q in:\n%s", c.want, rcp)
		}
		if strings.Contains(rcp, " "+c.cur) {
			t.Errorf("the amount still ends in %s:\n%s", c.cur, rcp)
		}
	}
}
