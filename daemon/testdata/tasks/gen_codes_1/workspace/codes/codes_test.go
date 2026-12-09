package codes

import "testing"

func TestErrorNamesItsCode(t *testing.T) {
	err := New(CartEmpty, "order 7")
	if got, want := err.Error(), "CART_EMPTY (1003): cart is empty: order 7"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !Is(err, CartEmpty) || Is(err, OrderNotFound) {
		t.Error("Is does not tell codes apart")
	}
}
