package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// A PROMPT THE PROVIDER DID NOT ANSWER IS NOT A SEVERED LINK (2026-12-11).
//
// A user on Gemini's free tier reported "linking failed" and replaced a key
// that worked, twice. What they saw: every refusal from the provider -- a
// daily request limit, an overloaded model, a malformed request -- drawn under
// "LINK SEVERED", the banner of a prompt that never reached the daemon. The
// link was fine. The daemon had answered, with the provider's refusal and its
// class, and the words under the banner said what to do; the banner said the
// opposite.
//
// So a failure the daemon reported with a class is NOT ANSWERED, and its
// footnote says the connection is fine. LINK SEVERED is kept for what it
// names: a prompt that never left (roleSevered) and a connection that dropped
// mid-turn, which no daemon is left to classify (roleUnanswered).

// roleProviderRefused is a prompt the daemon answered with the model
// provider's failure; roleDaemonRefused, with one of its own (an empty prompt,
// a spending limit the user set). Display-only, like roleSevered: buildHistory
// sends only the user's and the model's turns.
const (
	roleProviderRefused turnRole = roleApprovalLost + 1 + iota
	roleDaemonRefused
)

// notAnsweredLabel is as wide as severedLabel, so the rail is the same length.
const notAnsweredLabel = "▚▚ NOT ANSWERED "

// providerClasses are the daemon's classes (protocol's ErrorClass) for a
// failure of the model provider.
var providerClasses = map[string]bool{
	"rate_limited": true, "quota_exceeded": true, "context_too_large": true, "auth": true,
	"upstream_unavailable": true, "unavailable_tier": true, "privacy_refused": true, "unknown": true,
}

const (
	providerRefusedNote = "↳ the model provider did not answer this prompt; Mochiii's own connection is fine"
	daemonRefusedNote   = "↳ Mochiii did not send this prompt on; its connection is fine"
)

// unansweredRole is the role of a prompt the daemon received and did not
// answer, from the class it gave: none means the connection went before it
// could say (LINK SEVERED is then the truth).
func unansweredRole(class string) turnRole {
	switch {
	case class == "":
		return roleUnanswered
	case providerClasses[class]:
		return roleProviderRefused
	}
	return roleDaemonRefused
}

// renderUnanswered draws a prompt the daemon received and did not answer.
func renderUnanswered(t turn, width int) string {
	note := providerRefusedNote
	switch t.role {
	case roleUnanswered:
		return renderSevered(t.text, width, severedUnanswered)
	case roleDaemonRefused:
		note = daemonRefusedNote
	}
	var b strings.Builder
	if remaining := width - lipgloss.Width(notAnsweredLabel); remaining > 8 {
		dense, sparse := severedRail(remaining)
		b.WriteString(severedStyle.Render(notAnsweredLabel))
		b.WriteString(errorStyle.Render(dense))
		b.WriteString(helpStyle.Render(sparse))
	} else {
		b.WriteString(severedStyle.Render(strings.TrimRight(notAnsweredLabel, " ")))
	}
	b.WriteString("\n" + errorStyle.Render("  "+t.text))
	b.WriteString("\n" + helpStyle.Render("  "+note))
	return b.String()
}
