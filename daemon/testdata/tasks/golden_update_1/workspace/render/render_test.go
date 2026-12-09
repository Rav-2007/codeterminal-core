package render

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// golden compares got with testdata/<name>.golden, or rewrites it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from what was rendered:\n--- got\n%s--- want\n%s", path, got, want)
	}
}

var day = time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)

func TestInvoices(t *testing.T) {
	for name, inv := range map[string]Invoice{
		"invoice_basic": {Number: "INV-1001", Date: day, Customer: "Ada Lovelace", Currency: "EUR",
			Lines: []Line{{"Notebook", 2, 450}, {"Pen", 3, 125}}},
		"invoice_multi": {Number: "INV-1002", Date: day.AddDate(0, 0, 14), Customer: "Grace Hopper", Currency: "EUR",
			Lines: []Line{{"Desk lamp", 1, 3999}, {"Bulb", 4, 250}, {"Cable", 2, 899}, {"Shipping", 1, 500}}},
		"invoice_usd": {Number: "INV-1003", Date: day.AddDate(0, 1, 0), Customer: "Alan Turing", Currency: "USD",
			Lines: []Line{{"Chess set", 1, 2500}}},
	} {
		t.Run(name, func(t *testing.T) { golden(t, name, InvoiceText(inv)) })
	}
}

func TestReceipts(t *testing.T) {
	for name, r := range map[string]Receipt{
		"receipt_card":   {Number: "RCP-501", Paid: day, Customer: "Ada Lovelace", Currency: "EUR", AmountCents: 1275, Method: "card"},
		"receipt_refund": {Number: "RCP-502", Paid: day.AddDate(0, 0, 3), Customer: "Grace Hopper", Currency: "EUR", AmountCents: -899, Method: "card"},
		"receipt_gbp":    {Number: "RCP-503", Paid: day.AddDate(0, 2, 1), Customer: "Tim Berners-Lee", Currency: "GBP", AmountCents: 32050, Method: "bank transfer"},
	} {
		t.Run(name, func(t *testing.T) { golden(t, name, ReceiptText(r)) })
	}
}
