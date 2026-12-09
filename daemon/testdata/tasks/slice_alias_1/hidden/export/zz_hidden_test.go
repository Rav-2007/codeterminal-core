package export

import "testing"

func TestZZHiddenEachStatementHasOnlyItsOwnOrders(t *testing.T) {
	header := Header("Shop", "March")
	orders := []Line{{"ada", "Notebook", 450}, {"bob", "Pen", 125}, {"cy", "Lamp", 3999}, {"ada", "Ink", 300}, {"bob", "Desk", 20000}}
	got := ByCustomer(header, orders)
	for customer, want := range map[string][]string{"ada": {"Notebook", "Ink"}, "bob": {"Pen", "Desk"}, "cy": {"Lamp"}} {
		lines := got[customer]
		if len(lines) != 2+len(want) {
			t.Fatalf("%s's statement = %v", customer, lines)
		}
		if lines[0].Text != "Shop" || lines[1].Text != "Statement for March" {
			t.Errorf("%s's header = %v", customer, lines[:2])
		}
		for i, w := range want {
			if l := lines[2+i]; l.Customer != customer || l.Text != w {
				t.Errorf("%s's line %d = %v, want %s", customer, i, l, w)
			}
		}
	}
	if len(header) != 2 || header[0].Text != "Shop" || header[1].Text != "Statement for March" {
		t.Errorf("the header itself changed: %v", header)
	}
}
