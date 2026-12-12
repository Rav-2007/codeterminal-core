package render

import (
	"strings"
	"testing"
	"time"
)

func TestZZHiddenDatesAreWrittenOut(t *testing.T) {
	d := time.Date(2026, 7, 4, 0, 0, 0, 0, time.UTC)
	inv := InvoiceText(Invoice{Number: "X1", Date: d, Customer: "C", Currency: "EUR", Lines: []Line{{"A", 1, 100}}})
	if !strings.Contains(inv, "Date: 4 July 2026\n") {
		t.Errorf("the invoice's date is not written out:\n%s", inv)
	}
	rcp := ReceiptText(Receipt{Number: "X2", Paid: d.AddDate(0, 5, 21), Customer: "C", Currency: "EUR", AmountCents: 100, Method: "card"})
	if !strings.Contains(rcp, "Paid: 25 December 2026\n") {
		t.Errorf("the receipt's date is not written out:\n%s", rcp)
	}
	if strings.Contains(inv+rcp, "2026-") {
		t.Errorf("a date is still written as numbers:\n%s%s", inv, rcp)
	}
}
