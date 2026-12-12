// Package render writes invoices and receipts as the plain text the shop
// emails to customers.
package render

import (
	"fmt"
	"strings"
	"time"
)

// Line is one line of an invoice.
type Line struct {
	Item      string
	Qty       int
	UnitCents int64
}

// Invoice is a bill sent before payment.
type Invoice struct {
	Number   string
	Date     time.Time
	Customer string
	Currency string // EUR, USD or GBP
	Lines    []Line
}

// Receipt confirms a payment or a refund.
type Receipt struct {
	Number      string
	Paid        time.Time
	Customer    string
	Currency    string
	AmountCents int64 // negative for a refund
	Method      string
}

const dateLayout = "2 January 2006"

// symbols is each currency's symbol.
var symbols = map[string]string{"EUR": "€", "USD": "$", "GBP": "£"}

// money is cents as text in the currency.
func money(cents int64, currency string) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%s%d.%02d", sign, symbols[currency], cents/100, cents%100)
}

// InvoiceText is the invoice as the email's text.
func InvoiceText(inv Invoice) string {
	var b strings.Builder
	fmt.Fprintf(&b, "INVOICE %s\n", inv.Number)
	fmt.Fprintf(&b, "Date: %s\n", inv.Date.Format(dateLayout))
	fmt.Fprintf(&b, "To: %s\n\n", inv.Customer)
	var total int64
	for _, l := range inv.Lines {
		amount := int64(l.Qty) * l.UnitCents
		total += amount
		fmt.Fprintf(&b, "%-24s %3d x %12s = %12s\n", l.Item, l.Qty, money(l.UnitCents, inv.Currency),
			money(amount, inv.Currency))
	}
	fmt.Fprintf(&b, "\nTotal due: %s\n", money(total, inv.Currency))
	return b.String()
}

// ReceiptText is the receipt as the email's text.
func ReceiptText(r Receipt) string {
	var b strings.Builder
	kind := "RECEIPT"
	if r.AmountCents < 0 {
		kind = "REFUND"
	}
	fmt.Fprintf(&b, "%s %s\n", kind, r.Number)
	fmt.Fprintf(&b, "Paid: %s\n", r.Paid.Format(dateLayout))
	fmt.Fprintf(&b, "From: %s\n", r.Customer)
	fmt.Fprintf(&b, "Amount: %s by %s\n", money(r.AmountCents, r.Currency), r.Method)
	return b.String()
}
