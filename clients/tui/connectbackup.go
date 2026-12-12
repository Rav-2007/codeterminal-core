package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// /connect backup: A SECOND KEY, asked only when the provider in use cannot
// answer -- its daily limit used up, its credit spent, its key refused, or it
// is down (the daemon's fallback.go; docs/PROVIDER_FALLBACK.md). With none, a
// model server running on this computer is asked instead, if there is one. An
// answer the backup gave says so on the answer.
//
//	/connect backup              paste a key; its prefix says whose it is
//	/connect backup <provider>   paste a key for that provider
//	/connect backup <local url>  a model server on this computer, no key
//	/connect backup show         what the backup is
//	/connect backup forget       remove the backup key
//
// The same rule as /connect: no key is ever typed on the command line.

// errDaemonPredatesBackup is what a backup request gets from a daemon that
// does not name protocol.FeatureBackupKey: it is not sent, because that daemon
// would take the key as the key in use (sendConnect).
var errDaemonPredatesBackup = errors.New("the Mochiii service answering here predates the backup key, so nothing " +
	"was sent and the key in use is unchanged: restart it after updating")

// connectBackupArg reports whether arg is one of /connect backup's forms.
// Whatever follows "backup" must be a subcommand or a place a key goes, never
// a key: anything else is refused as a probable one, as for /connect.
func connectBackupArg(arg string) bool {
	rest, ok := strings.CutPrefix(arg, "backup")
	if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
		return false
	}
	switch rest = strings.TrimSpace(rest); rest {
	case "", "show", "forget":
		return true
	}
	_, isBase := connectBaseArg(rest)
	return isBase
}

// connectArg runs /connect with an argument that is a provider, an address, or
// a backup form; base is connectBaseArg's answer for the first two.
func (m chatModel) connectArg(arg, base string) (tea.Model, tea.Cmd) {
	if !connectBackupArg(arg) {
		return m.beginConnectTo(base)
	}
	rest := strings.TrimSpace(strings.TrimPrefix(arg, "backup"))
	switch rest {
	case "show", "forget":
		return m, submitConnect(m.clientName, protocol.ConnectRequest{
			ProtocolVersion: protocol.ProtocolVersion, Connect: true, Backup: true,
			Show: rest == "show", Forget: rest == "forget",
		})
	}
	base, _ = connectBaseArg(rest)
	switch {
	case base == localRowID:
		m.appendTurn(turn{role: roleAssistant, local: true, text: "A model server on this computer needs no setting up as " +
			"the backup: with no backup key, Mochiii asks whichever one is running (Ollama, LM Studio, llama.cpp, vLLM) " +
			"when the provider in use cannot answer. To make a particular one the backup, give its address: " +
			"/connect backup http://localhost:11434/v1"})
		m.refreshViewport()
		return m, nil
	case base != "" && isLocalBase(base):
		m.appendTurn(turn{role: roleAssistant, local: true, text: "asking the model server at " + sanitizeText(base) + "…"})
		m.refreshViewport()
		return m, submitConnect(m.clientName, protocol.ConnectRequest{
			ProtocolVersion: protocol.ProtocolVersion, Connect: true, Backup: true, APIBase: base,
		})
	}
	where := "the provider it is from (most keys say so themselves)"
	if base != "" {
		where = providerLabel(base)
	}
	m.appendTurn(turn{role: roleAssistant, local: true, text: "Paste a BACKUP key below, for " + where + ". It is " +
		"checked with that provider and kept beside the key in use, which it never replaces: it is asked only when " +
		"the provider in use cannot answer, and an answer it gives says so. The key is not shown as you type; " +
		"Esc cancels."})
	next, cmd := m.beginConnect()
	cm := next.(chatModel)
	cm.connectBase, cm.connectBackup = base, true
	return cm, cmd
}

// formatBackupResult is what the daemon said about the backup.
func formatBackupResult(r protocol.ConnectResponse) string {
	var b strings.Builder
	model := ""
	if r.Model != "" {
		model = ", answering with " + sanitizeText(r.Model)
	}
	switch r.Outcome {
	case protocol.ConnectAccepted:
		if r.MaskedKey == "" {
			fmt.Fprintf(&b, "Backup set: %s%s. %s", providerLabel(r.APIBase), model, capitalize(sanitizeText(r.Detail)))
		} else {
			fmt.Fprintf(&b, "Backup set: %s with key %s%s. %s", providerLabel(r.APIBase), r.MaskedKey, model,
				capitalize(sanitizeText(r.Detail)))
		}
	case protocol.ConnectUnverified:
		fmt.Fprintf(&b, "Backup saved: %s for %s%s, but NOT verified: %s", r.MaskedKey, providerLabel(r.APIBase), model,
			sanitizeText(r.Detail))
	case protocol.ConnectRejected:
		fmt.Fprintf(&b, "That backup key was refused by %s: %s\nNothing was stored.", providerLabel(r.APIBase), sanitizeText(r.Detail))
	case protocol.ConnectNeedsProvider:
		fmt.Fprintf(&b, "That key was sent nowhere and nothing was stored: %s.\n\nSay which provider it is from, then paste it again:",
			sanitizeText(r.Detail))
		for _, id := range r.Candidates {
			b.WriteString("\n  /connect backup " + sanitizeText(id))
		}
	case protocol.ConnectRemoved:
		b.WriteString("Backup: " + sanitizeText(r.Detail) + ".")
	case protocol.ConnectShown:
		switch {
		case r.MaskedKey != "" && r.MaskedKey != "(none)":
			fmt.Fprintf(&b, "Backup: %s with key %s%s — %s.", providerLabel(r.APIBase), r.MaskedKey, model, sanitizeText(r.Detail))
		case r.APIBase != "":
			fmt.Fprintf(&b, "Backup: %s%s — %s.", providerLabel(r.APIBase), model, sanitizeText(r.Detail))
		default:
			b.WriteString("Backup: " + sanitizeText(r.Detail) + ". Add one with /connect backup <provider>.")
		}
	default:
		fmt.Fprintf(&b, "connect backup: unrecognised outcome %q from the daemon", r.Outcome)
	}
	for _, note := range r.Notes {
		b.WriteString("\n\nNOTE: " + sanitizeText(note))
	}
	return b.String()
}

// fallbackNote is the line saying the backup answered, from a stream message's
// notices; "" when none says so. For the one-shot and headless runs, which
// show no other notice.
func fallbackNote(ds []protocol.Degradation) string {
	for _, d := range ds {
		if d.Component == protocol.DegradedProviderFallback {
			return sanitizeText(d.Detail)
		}
	}
	return ""
}
