//go:build !windows

package tui

import (
	"os"
	"testing"
)

// The real display, only when asked: MOCHIII_X11_LIVE holds the text some other
// program owns as PRIMARY. A developer check of xprimary.go against a real X
// server or Xwayland; never in CI, which has no display.
func TestLiveXPrimaryReadsTheSelection(t *testing.T) {
	want := os.Getenv("MOCHIII_X11_LIVE")
	if want == "" {
		t.Skip("set MOCHIII_X11_LIVE to the text PRIMARY holds, on a desktop")
	}
	got, ok := readXPrimary()
	if !ok || got != want {
		t.Fatalf("PRIMARY read as %q (ok=%t), want %q", got, ok, want)
	}
}

func TestXDisplayNumberIsLocalOnly(t *testing.T) {
	for d, want := range map[string]string{":0": "0", ":1.0": "1", "unix:12": "12"} {
		if got, ok := xDisplayNumber(d); !ok || got != want {
			t.Errorf("%q → %q ok=%t, want %q", d, got, ok, want)
		}
	}
	for _, d := range []string{"", "host:0", "/private/tmp/xquartz:0", ":", ":x"} {
		if _, ok := xDisplayNumber(d); ok {
			t.Errorf("%q taken as a local display", d)
		}
	}
}
