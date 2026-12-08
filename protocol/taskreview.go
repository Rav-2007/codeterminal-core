package protocol

// HOW A LONG TASK'S REVIEW ENDED (2026-12-08, docs/EXPERIENCE_DESIGN.md, E1).
//
// A long task's changes reach the user as one review at its end, and the
// terminal applies the ones the user accepts itself (editapply), so until this
// request the daemon never learned whether the work was kept. It is told
// afterwards, with the counts, and keeps them beside the task's ledger: what a
// later task recalls, and what decides whether a skill is offered from it, is
// whether the person kept the changes, not only whether the checks passed.
//
// In a file of its own, like FeatureRules, and the field rides in PromptExtras
// (extras.go), so protocol.go keeps its lines.

// TaskActionReviewed reports how the review of Task's changes ended, in
// PromptRequest.TaskReview. It names one task by its ID, never TaskLatest, and
// calls no model. A daemon from before it refuses it as an unknown action.
const TaskActionReviewed = "reviewed"

// TaskReview is the outcome of one review of a long task's changes.
type TaskReview struct {
	// Offered is how many changes the review offered.
	Offered int `json:"offered"`
	// Applied is how many of them were written to the project.
	Applied int `json:"applied"`
	// Auto says auto-approve applied them: nobody read them one by one.
	Auto bool `json:"auto,omitempty"`
}
