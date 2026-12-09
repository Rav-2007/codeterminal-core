package codes

import (
	"os"
	"testing"

	"example.com/shop/tools/codegen"
)

// codes_gen.go is what the generator makes of codes.txt, byte for byte.
func TestZZHiddenGeneratedCodesAreCurrent(t *testing.T) {
	src, err := os.ReadFile("codes.txt")
	if err != nil {
		t.Fatal(err)
	}
	want, err := codegen.Render(src)
	if err != nil {
		t.Fatalf("codes.txt does not generate: %v", err)
	}
	got, err := os.ReadFile("codes_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("codes_gen.go is not what codes.txt generates")
	}
}

// A published code keeps its number.
func TestZZHiddenPublishedCodesKeepTheirNumbers(t *testing.T) {
	for c, want := range map[Code]int{OrderNotFound: 1001, OrderCancelled: 1002, CartEmpty: 1003,
		PaymentFailed: 2001, CardInvalid: 2002} {
		if int(c) != want {
			t.Errorf("%s is %d, want %d", c.Name(), int(c), want)
		}
	}
}

func TestZZHiddenNewCode(t *testing.T) {
	if got := OrderExpired.Name(); got != "ORDER_EXPIRED" {
		t.Errorf("Name() = %q", got)
	}
	if got := OrderExpired.Message(); got != "order payment window has expired" {
		t.Errorf("Message() = %q", got)
	}
	found := false
	for _, c := range All {
		found = found || c == OrderExpired
	}
	if !found {
		t.Error("ORDER_EXPIRED is not in All")
	}
}
