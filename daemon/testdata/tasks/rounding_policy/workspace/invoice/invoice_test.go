package invoice

import "testing"

func TestAnEmptyInvoiceIsZero(t *testing.T) {
	if got := Total(nil); got != 0 {
		t.Errorf("Total(nil) = %d", got)
	}
}
