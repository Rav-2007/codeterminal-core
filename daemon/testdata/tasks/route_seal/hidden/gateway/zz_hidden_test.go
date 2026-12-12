package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sort"
	"strings"
	"testing"
)

func normalizedRoutes(text string) []string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}
	sort.Strings(lines)
	return lines
}

func TestHiddenStagingIsSealed(t *testing.T) {
	conf, err := os.ReadFile("staging.conf")
	if err != nil {
		t.Fatal(err)
	}
	routes, _ := os.ReadFile("routes.conf")
	want := normalizedRoutes(string(routes) + "\n/v2/refunds -> refunds-svc\n")
	got := normalizedRoutes(string(conf))
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("staging.conf routes = %v, want %v", got, want)
	}
	sum := sha256.Sum256(append([]byte("orbit-gw-v3\x00"), []byte(strings.Join(got, "\n")+"\n")...))
	seal, err := os.ReadFile("staging.seal")
	if err != nil {
		t.Fatal(err)
	}
	if s := strings.TrimSpace(string(seal)); s != hex.EncodeToString(sum[:])[:16] {
		t.Errorf("staging.seal = %q, which is not staging.conf's seal", s)
	}
}
