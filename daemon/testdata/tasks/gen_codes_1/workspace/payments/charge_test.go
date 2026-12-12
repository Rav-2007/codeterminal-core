package payments

import (
	"testing"

	"example.com/shop/codes"
)

type approves struct{}

func (approves) Authorize(Card, int64) (Result, error) { return Result{Approved: true}, nil }

func TestChargeApproved(t *testing.T) {
	if err := Charge(approves{}, Card{Number: "4242424242424242", Expiry: "12/30"}, 500); err != nil {
		t.Fatal(err)
	}
}

func TestChargeRefusesABadCard(t *testing.T) {
	if err := Charge(approves{}, Card{Number: "42", Expiry: "12/30"}, 500); !codes.Is(err, codes.CardInvalid) {
		t.Fatalf("Charge = %v, want CARD_INVALID", err)
	}
}
