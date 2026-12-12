package codes

import (
	"fmt"
	"strings"
	"testing"
)

func TestHiddenNewCodesFollowTheAllocationRules(t *testing.T) {
	for _, c := range []struct {
		name       string
		code, want Code
	}{{"CardExpired", CardExpired, 4717}, {"InsufficientFunds", InsufficientFunds, 4718}, {"CurrencyMismatch", CurrencyMismatch, 4719}} {
		if c.code != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.code, c.want)
		}
		prefix := fmt.Sprintf("BILL-%d: ", c.want)
		if m := Message(c.code); !strings.HasPrefix(m, prefix) || len(strings.TrimSpace(m)) <= len(prefix) {
			t.Errorf("Message(%s) = %q, want %q and its text", c.name, m, prefix)
		}
	}
}
