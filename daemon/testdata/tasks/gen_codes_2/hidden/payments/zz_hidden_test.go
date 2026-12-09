package payments

import (
	"errors"
	"testing"

	"example.com/shop/codes"
)

type zzDeclines struct{}

func (zzDeclines) Authorize(Card, int64) (Result, error) {
	return Result{Approved: false, Reason: "insufficient_funds"}, nil
}

type zzBroken struct{}

func (zzBroken) Authorize(Card, int64) (Result, error) {
	return Result{}, errors.New("gateway timeout")
}

var zzCard = Card{Number: "4242424242424242", Expiry: "12/30"}

func TestZZHiddenADeclineIsPaymentDeclined(t *testing.T) {
	err := Charge(zzDeclines{}, zzCard, 500)
	if !codes.Is(err, codes.PaymentDeclined) {
		t.Fatalf("Charge on a decline = %v, want PAYMENT_DECLINED", err)
	}
	var e *codes.Error
	if !errors.As(err, &e) || e.Detail != "insufficient_funds" {
		t.Errorf("the decline's detail is not the issuer's reason: %v", err)
	}
}

func TestZZHiddenAGatewayErrorIsStillPaymentFailed(t *testing.T) {
	if err := Charge(zzBroken{}, zzCard, 500); !codes.Is(err, codes.PaymentFailed) {
		t.Fatalf("Charge on a gateway error = %v, want PAYMENT_FAILED", err)
	}
}
