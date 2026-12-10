package protocol

import "time"

// A LONG TASK CUT OFF, OFFERED AT THE NEXT LAUNCH (2026-12-10, docs/RESUME_OFFER.md).
//
// A long task saves its ledger after every segment, so a task cut off by a
// crash, a restart or a closed terminal can always be carried on with
// /task resume -- but only by someone who remembers it is there. A client that
// declares CapTaskOffer on its handshake is told, once per interruption, about
// the workspace's latest task when it was cut off, and shows one line naming
// the commands. It is a line, never a question: launching must not block, and
// it calls no model.
//
// In a file of its own, like TaskReview, and the field rides in
// HandshakeExtras (extras.go), so protocol.go keeps its lines.

// CapTaskOffer asks the daemon to report a long task that was cut off
// (HandshakeExtras.TaskOffer). A terminal declares it on the one connection it
// opens at launch and on no other, so the offer is made once per launch at
// most, and the daemon records that it was made only then.
const CapTaskOffer = "task_offer"

// TaskOffer is the workspace's latest long task, reported because it was cut
// off before it finished.
type TaskOffer struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
	// Goal is what the user asked for, shortened. It is the user's own text,
	// read back from the task's ledger: a client still treats it as text to
	// sanitise before it reaches a terminal.
	Goal string `json:"goal,omitempty"`
	// Interrupted says Mochiii itself stopped while the task ran -- a crash, a
	// kill, a restart -- so the segment in flight was lost. False means the
	// task was stopped: its client went away (a closed terminal, a dropped
	// connection, or esc, which the daemon cannot tell apart).
	Interrupted bool `json:"interrupted,omitempty"`
	// Updated is when the task last saved its state.
	Updated time.Time `json:"updated"`
	// Segments, USD and FilesChanged are where it stands: the segments run,
	// what every run of it has spent, and the files its saved changes touch.
	Segments     int     `json:"segments"`
	USD          float64 `json:"usd,omitempty"`
	FilesChanged int     `json:"files_changed,omitempty"`
}
