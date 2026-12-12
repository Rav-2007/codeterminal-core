package protocol

// REWIND: GO BACK TO BEFORE AN EARLIER QUESTION (docs/REWIND.md).
//
// The terminal's /rewind (and esc esc) takes the chat back to before a question
// the user chooses, and puts back what the answers from that question on
// changed in the project. It is a HistoryRequest action, so the daemon that
// keeps the chat is the one that cuts it, under the chat's own lock.
//
// THE POINT IS NAMED BY POSITION FROM THE END, NOT BY A ROW ID. A fold or a
// /compact writes the chat again with new ids, but only ever at its front, so
// "the third question from the end" still means the same question afterwards.
// The question's text and the chat's revision go with it: if either no longer
// matches, the chat moved since the list was drawn and nothing is done.

// HistoryRewind is the action: list the questions, or rewind to one.
const HistoryRewind = "rewind"

// FeatureRewind: HistoryRewind is understood. An older daemon answers it with
// "unknown history action", which changes nothing.
const FeatureRewind = "rewind"

// RewindRequest rides on HistoryRequest (HistoryRequestExtras.Rewind).
type RewindRequest struct {
	// List asks only for the questions the chat can go back to
	// (RewindResult.Questions) and the revision to name with the choice.
	List bool `json:"list,omitempty"`
	// Drop is how many of the newest stored questions go, the chosen one
	// included: 1 is the last question.
	Drop int `json:"drop,omitempty"`
	// Question is the chosen question as the list gave it.
	Question string `json:"question,omitempty"`
	// Revision is the ChatRevision the list was given with.
	Revision string `json:"revision,omitempty"`
	// Chat cuts the conversation; Files puts back what the answers changed.
	// At least one.
	Chat  bool `json:"chat,omitempty"`
	Files bool `json:"files,omitempty"`
	// Sessions are the backup sessions this window's reviews made for the
	// questions that go, as the client was given them
	// (editapply.NewBackupSessionDir). The daemon accepts only folders in the
	// project's own backups.
	Sessions []string `json:"sessions,omitempty"`
}

// RewindQuestion is one question the chat can go back to.
type RewindQuestion struct {
	Text string `json:"text"`
	// At is when it was stored (RFC 3339), "" if unknown.
	At string `json:"at,omitempty"`
}

// RewindResult rides on HistoryResponse (HistoryExtras.Rewind).
type RewindResult struct {
	// Questions, on a List, newest first.
	Questions []RewindQuestion `json:"questions,omitempty"`
	// Removed is how many messages left the chat.
	Removed int `json:"removed,omitempty"`
	// Restored is how many files edits had changed were put back as they were,
	// or removed when an edit had made them.
	Restored int `json:"restored,omitempty"`
	// Undeleted are paths deleted since that question and now back; Unmoved
	// are moves undone, as "to → from".
	Undeleted []string `json:"undeleted,omitempty"`
	Unmoved   []string `json:"unmoved,omitempty"`
	// Kept are files left as they are, each with why: "app/x.go: changed since".
	Kept []string `json:"kept,omitempty"`
	// Stopped says why putting files back stopped part way. The chat is then
	// left as it was, so what was not put back can still be.
	Stopped string `json:"stopped,omitempty"`
}
