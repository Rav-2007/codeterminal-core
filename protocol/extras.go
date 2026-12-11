package protocol

// WIRE FIELDS GROW HERE, NOT IN protocol.go (2026-11-27).
//
// The retrieval eval indexes this repository in fixed windows of lines, so a
// line added high in protocol.go moves every window under it -- measured twice
// (workspacetag.go has the story). So the messages that keep gaining fields
// each embed ONE struct defined in this file, written into protocol.go in the
// place of a line that was there before. encoding/json promotes an embedded
// struct's fields, so on the wire they are ordinary keys of the same object:
// nothing about the message's shape says where in the Go source a field lives.

// HistoryExtras is embedded in HistoryResponse.
type HistoryExtras struct {
	// Usage, on HistoryCompact's answer, is what writing the summary cost: a
	// model call like any other, so the client's /usage counts it. Additive.
	Usage *TurnUsage `json:"usage,omitempty"`
	// FoldedSaved, on HistorySave's answer, says the saved copy took the
	// earlier messages the client sent (HistoryRequestExtras.Folded) in place of
	// the summary standing in for them. Additive.
	FoldedSaved bool `json:"folded_saved,omitempty"`
	// Rewind is HistoryRewind's answer (rewind.go). Additive.
	Rewind *RewindResult `json:"rewind,omitempty"`
}

// TokenExtras is embedded in TokenResponse.
type TokenExtras struct {
	// Fold, on a message of its own ahead of the answer, says the daemon
	// summarised the oldest part of the conversation instead of dropping it
	// (fold.go). Sent only to a client that declared CapFold. Additive.
	Fold *FoldInfo `json:"fold,omitempty"`
	// SkillDraft, on the Done of a TaskActionSkill request, is the skill the
	// model drafted from a finished task, for the client to show and write
	// only on the user's yes (skilldraft.go). Additive.
	SkillDraft *SkillFetch `json:"skill_draft,omitempty"`
	// Attached, on a message of its own ahead of the answer, is what the
	// daemon did with each file the question mentioned (attached.go). Sent
	// only when the request carried one. Additive.
	Attached []AttachedFile `json:"attached,omitempty"`
}

// HistoryRequestExtras is embedded in HistoryRequest.
type HistoryRequestExtras struct {
	// Folded, on HistorySave, is the conversation's earlier part as the client
	// still shows it: the messages a fold summarised and the daemon no longer
	// keeps. The saved copy then holds them in place of the summary. Used only
	// for a chat that was never saved and begins with a summary; ignored
	// otherwise. Additive.
	Folded []Turn `json:"folded,omitempty"`
	// Rewind is HistoryRewind's request (rewind.go). Additive.
	Rewind *RewindRequest `json:"rewind,omitempty"`
}

// HandshakeExtras is embedded in HandshakeResponse.
type HandshakeExtras struct {
	// Instructions is this project's MOCHIII.md as the daemon sees it
	// (instructions.go), sent only to a client that declared CapInstructions,
	// and only when there is a file or an answer to report. Additive.
	Instructions *InstructionsState `json:"instructions,omitempty"`
	// TaskOffer is the workspace's latest long task when it was cut off and has
	// not been offered since (taskoffer.go), sent only to a client that
	// declared CapTaskOffer. Additive.
	TaskOffer *TaskOffer `json:"task_offer,omitempty"`
}

// PromptExtras is embedded in PromptRequest.
type PromptExtras struct {
	// Skill names a skill the user ran for this question (`/skills <name> ...`,
	// `--skill`; instructions.go): the daemon puts it beside the question and,
	// when its allowed-tools names tools, gives the turn only those. Additive.
	Skill string `json:"skill,omitempty"`
	// TaskReview is how the review of Task's changes ended, sent with
	// TaskActionReviewed (taskreview.go). Additive.
	TaskReview *TaskReview `json:"task_review,omitempty"`
}

// ApprovalExtras is embedded in ToolApprovalRequest.
type ApprovalExtras struct {
	// Auto is the daemon's answer for a client whose auto-approve is on: ONE
	// RULE FOR EVERY CLIENT (daemon/autorule.go), so the terminal and VS Code
	// never answer the same call differently. nil from a daemon that predates
	// it: auto-approve then answers nothing, and the person is asked. Additive.
	Auto *AutoVerdict `json:"auto,omitempty"`
}

// AutoVerdict is whether auto-approve may answer one call.
type AutoVerdict struct {
	// Asks is why auto-approve leaves this call to the person, in words for
	// them ("it runs a command, which can send your files anywhere"); "" means
	// it may answer yes.
	Asks string `json:"asks,omitempty"`
}
