// Package codes holds the billing service's error codes and their messages.
package codes

// Code is a billing error code.
type Code int

// The billing service's error codes, in the order they were added.
const (
	InvalidAmount     Code = 4700
	UnknownCustomer   Code = 4701
	CurrencyUnknown   Code = 4702
	InvoiceNotFound   Code = 4703
	PaymentRejected   Code = 4704
	RefundTooLarge    Code = 4705
	TaxRegionUnknown  Code = 4706
	AccountSuspended  Code = 4707
	LimitExceeded     Code = 4708
	CouponExpired     Code = 4709
	CouponUnknown     Code = 4710
	DuplicateInvoice  Code = 4711
	InvoiceLocked     Code = 4713
	RefundWindowEnded Code = 4714
	CardExpired       Code = 4717
	InsufficientFunds Code = 4718
	CurrencyMismatch  Code = 4719
)

// Message is the text an error code is shown with.
func Message(c Code) string {
	switch c {
	case InvalidAmount:
		return "BILL-4700: invalid amount"
	case UnknownCustomer:
		return "BILL-4701: unknown customer"
	case CurrencyUnknown:
		return "BILL-4702: unknown currency"
	case InvoiceNotFound:
		return "BILL-4703: invoice not found"
	case PaymentRejected:
		return "BILL-4704: payment rejected"
	case RefundTooLarge:
		return "BILL-4705: refund larger than the payment"
	case TaxRegionUnknown:
		return "BILL-4706: unknown tax region"
	case AccountSuspended:
		return "BILL-4707: account suspended"
	case LimitExceeded:
		return "BILL-4708: limit exceeded"
	case CouponExpired:
		return "BILL-4709: coupon expired"
	case CouponUnknown:
		return "BILL-4710: unknown coupon"
	case DuplicateInvoice:
		return "BILL-4711: duplicate invoice"
	case InvoiceLocked:
		return "BILL-4713: invoice locked"
	case RefundWindowEnded:
		return "BILL-4714: refund window ended"
	case CardExpired:
		return "BILL-4717: card expired"
	case InsufficientFunds:
		return "BILL-4718: insufficient funds"
	case CurrencyMismatch:
		return "BILL-4719: currency mismatch"
	}
	return "BILL-0000: unknown error"
}
