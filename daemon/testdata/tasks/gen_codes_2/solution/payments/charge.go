// Package payments charges a card through the card network's gateway.
package payments

import "example.com/shop/codes"

// Card is what the customer entered.
type Card struct {
	Number string
	Expiry string // MM/YY
}

// Result is the gateway's answer to an authorization.
type Result struct {
	Approved bool
	// Reason is the issuer's reason for a decline, such as
	// "insufficient_funds" or "do_not_honor".
	Reason string
}

// Gateway is the card network.
type Gateway interface {
	Authorize(card Card, cents int64) (Result, error)
}

// Charge takes cents from the card.
func Charge(g Gateway, card Card, cents int64) error {
	if len(card.Number) < 12 || len(card.Expiry) != 5 {
		return codes.New(codes.CardInvalid, "")
	}
	res, err := g.Authorize(card, cents)
	if err != nil {
		return codes.New(codes.PaymentFailed, err.Error())
	}
	if !res.Approved {
		return codes.New(codes.PaymentDeclined, res.Reason)
	}
	return nil
}
