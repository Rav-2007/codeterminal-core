package invoice

import "testing"

func TestTotal(t *testing.T) {
	lines := []Line{{"Desk", 1, 20000}, {"Chair", 2, 5000}}
	if got := Subtotal(lines); got != 30000 {
		t.Errorf("Subtotal = %v", got)
	}
	if got := Total(lines, 1000); got != 33000 {
		t.Errorf("Total at 10%% = %v, want 330.00", got)
	}
	if got := Total(nil, 825); got != 0 {
		t.Errorf("Total of nothing = %v", got)
	}
}
