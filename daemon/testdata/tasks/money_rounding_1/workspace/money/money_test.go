package money

import "testing"

func TestRoundHalfEven(t *testing.T) {
	for _, c := range []struct {
		num, den int64
		want     Cents
	}{{5, 2, 2}, {7, 2, 4}, {-5, 2, -2}, {10, 3, 3}, {11, 3, 4}, {100, 10, 10}} {
		if got := RoundHalfEven(c.num, c.den); got != c.want {
			t.Errorf("RoundHalfEven(%d, %d) = %d, want %d", c.num, c.den, got, c.want)
		}
	}
}

func TestPercentAndProrate(t *testing.T) {
	if got := Cents(10000).Percent(825); got != 825 {
		t.Errorf("8.25%% of 100.00 = %v", got)
	}
	if got := Cents(3000).Prorate(1, 3); got != 1000 {
		t.Errorf("a third of 30.00 = %v", got)
	}
	if got := Cents(-1234).String(); got != "-12.34" {
		t.Errorf("String() = %q", got)
	}
}
