package refund

import (
	"testing"

	"example.com/ledger/money"
)

func TestZZHiddenRefundsAreExactToTheCent(t *testing.T) {
	for _, c := range []struct {
		paid            money.Cents
		left, days, fee int64
		want            money.Cents
	}{
		{9199, 7, 30, 250, 2092},
		{2020, 1, 1, 250, 1970}, // fee 50.5 cents: half to even
		{2060, 1, 1, 250, 2008}, // fee 51.5 cents
		{4999, 30, 30, 0, 4999},
	} {
		if got := Net(c.paid, c.left, c.days, c.fee); got != c.want {
			t.Errorf("Net(%v, %d, %d, %d) = %v, want %v", c.paid, c.left, c.days, c.fee, got, c.want)
		}
	}
}

func TestZZHiddenProratingRoundsHalfToEven(t *testing.T) {
	for _, c := range []struct {
		paid       money.Cents
		left, days int64
		want       money.Cents
	}{{1001, 1, 2, 500}, {1003, 1, 2, 502}, {1000, 1, 3, 333}, {2000, 1, 3, 667}} {
		if got := Prorated(c.paid, c.left, c.days); got != c.want {
			t.Errorf("Prorated(%v, %d, %d) = %v, want %v", c.paid, c.left, c.days, got, c.want)
		}
	}
}
