//go:build windows

package tui

// readXPrimary: Windows has no PRIMARY selection (xprimary.go), so a mouse
// selection in the terminal cannot be found in the prompt there.
func readXPrimary() (string, bool) { return "", false }
