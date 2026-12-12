// Package refund works out what a cancelled subscription gets back.
package refund

import "example.com/ledger/money"

// Prorated is the unused part of what was paid: daysLeft of days.
func Prorated(paid money.Cents, daysLeft, days int64) money.Cents {
	return paid.Prorate(daysLeft, days)
}

// Net is the prorated refund less the cancellation fee, feeBP basis points of
// that refund.
func Net(paid money.Cents, daysLeft, days, feeBP int64) money.Cents {
	r := Prorated(paid, daysLeft, days)
	return r - r.Percent(feeBP)
}
