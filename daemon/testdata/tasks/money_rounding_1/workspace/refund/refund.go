// Package refund works out what a cancelled subscription gets back.
package refund

import (
	"math"

	"example.com/ledger/money"
)

// Prorated is the unused part of what was paid: daysLeft of days.
func Prorated(paid money.Cents, daysLeft, days int64) money.Cents {
	return money.Cents(math.Round(float64(paid) * float64(daysLeft) / float64(days)))
}

// Net is the prorated refund less the cancellation fee, feeBP basis points of
// that refund.
func Net(paid money.Cents, daysLeft, days, feeBP int64) money.Cents {
	r := Prorated(paid, daysLeft, days)
	fee := money.Cents(float64(r) * float64(feeBP) / 10000)
	return r - fee
}
