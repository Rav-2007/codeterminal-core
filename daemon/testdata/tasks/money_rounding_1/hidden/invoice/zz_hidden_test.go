package invoice

import (
	"testing"

	"example.com/ledger/money"
)

func TestZZHiddenTotalsAreExactToTheCent(t *testing.T) {
	for _, c := range []struct {
		lines []Line
		taxBP int64
		want  money.Cents
	}{
		{[]Line{{"Notebook", 3, 1999}}, 825, 6492},
		{[]Line{{"Pencil", 1, 200}}, 25, 200}, // tax 0.5 cent: half to even
		{[]Line{{"Pencil", 1, 600}}, 25, 602}, // tax 1.5 cents: half to even
		{[]Line{{"Ruler", 1, 1000}}, 5, 1000}, // tax 0.5 cent
		{[]Line{{"Ink", 7, 333}}, 1950, 2786}, // tax 454.545 cents
		{[]Line{{"Paper", 1, 1}}, 10000, 2},
	} {
		if got := Total(c.lines, c.taxBP); got != c.want {
			t.Errorf("Total(%v, %d) = %v, want %v", c.lines, c.taxBP, got, c.want)
		}
	}
}
