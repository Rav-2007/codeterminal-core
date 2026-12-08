package codes

import "testing"

func TestMessagesNameTheirCode(t *testing.T) {
	if got := Message(InvalidAmount); got != "BILL-4700: invalid amount" {
		t.Errorf("Message(InvalidAmount) = %q", got)
	}
}
