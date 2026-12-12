package refund

import "testing"

func TestProrated(t *testing.T) {
	if got := Prorated(3000, 10, 30); got != 1000 {
		t.Errorf("Prorated = %v, want 10.00", got)
	}
	if got := Prorated(3000, 0, 30); got != 0 {
		t.Errorf("Prorated with no days left = %v", got)
	}
}

func TestNet(t *testing.T) {
	if got := Net(3000, 15, 30, 1000); got != 1350 {
		t.Errorf("Net = %v, want 13.50", got)
	}
}
