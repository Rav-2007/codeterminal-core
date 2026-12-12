// Package export writes each customer's statement.
package export

import "fmt"

// Line is one line of a statement.
type Line struct {
	Customer string
	Text     string
	Cents    int64
}

// Header is the lines at the top of every statement.
func Header(shop string, month string) []Line {
	h := make([]Line, 0, 8)
	h = append(h, Line{Text: shop})
	h = append(h, Line{Text: "Statement for " + month})
	return h
}

// ByCustomer is each customer's statement: the header, then the customer's
// own orders in the order given.
func ByCustomer(header []Line, orders []Line) map[string][]Line {
	out := map[string][]Line{}
	for _, o := range orders {
		if _, ok := out[o.Customer]; !ok {
			out[o.Customer] = append([]Line(nil), header...) // a copy: appending to header itself would write into the next statement
		}
		out[o.Customer] = append(out[o.Customer], o)
	}
	return out
}

// Render is a statement as text.
func Render(lines []Line) string {
	s := ""
	for _, l := range lines {
		if l.Customer == "" {
			s += l.Text + "\n"
			continue
		}
		s += fmt.Sprintf("  %-20s %8.2f\n", l.Text, float64(l.Cents)/100)
	}
	return s
}
