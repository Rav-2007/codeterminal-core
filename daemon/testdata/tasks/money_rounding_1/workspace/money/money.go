// Package money is amounts of money as whole cents.
//
// Every rounding in billing is half to even ("banker's rounding"), through
// RoundHalfEven or the methods built on it. Amounts never pass through
// float64: binary fractions cannot hold most cent values, and the cents lost
// show up on customers' bills.
package money

import "fmt"

// Cents is an amount in cents.
type Cents int64

// RoundHalfEven is num/den rounded to the nearest whole cent, a half going to
// the even neighbour. den must be positive.
func RoundHalfEven(num, den int64) Cents {
	if den <= 0 {
		panic("money: RoundHalfEven needs a positive denominator")
	}
	neg := num < 0
	if neg {
		num = -num
	}
	q, r := num/den, num%den
	if 2*r > den || (2*r == den && q%2 == 1) {
		q++
	}
	if neg {
		q = -q
	}
	return Cents(q)
}

// Percent is bp basis points (hundredths of a percent) of c: 825 is 8.25%.
func (c Cents) Percent(bp int64) Cents { return RoundHalfEven(int64(c)*bp, 10000) }

// Prorate is part/whole of c.
func (c Cents) Prorate(part, whole int64) Cents { return RoundHalfEven(int64(c)*part, whole) }

// Times is c multiplied by n.
func (c Cents) Times(n int64) Cents { return c * Cents(n) }

func (c Cents) String() string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}
