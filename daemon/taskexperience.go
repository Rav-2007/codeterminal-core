package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/protocol"
)

// EXPERIENCE, PART E1 (2026-12-08, docs/EXPERIENCE_DESIGN.md): what a long
// task leaves behind for later work to use. Two things the ledger did not say:
//
//   - WHICH SKILLS IT USED. A skill the model opened with read_skill, the one
//     the user ran the task with (/skills <name>, --skill), and a skill script
//     run_skill_script ran. Recorded on the ledger as the task runs, so a later
//     task that recalls this one sees what procedure produced it.
//
//   - WHAT THE PERSON KEPT. The terminal applies a review itself, so it tells
//     the daemon afterwards how many changes were offered and how many applied
//     (protocol.TaskActionReviewed). Kept in review.json BESIDE the ledger, not
//     in it: latestTaskID picks "the latest task" by ledger.json's time, and a
//     review of an old task must not make it the one /task resume picks.

const (
	// How a task used a skill.
	skillHowRead   = "read"   // opened with read_skill
	skillHowRan    = "ran"    // the user ran the task with it
	skillHowScript = "script" // one of its scripts ran

	// maxTaskSkills bounds the skills one ledger lists.
	maxTaskSkills = 16
	// maxTaskReviewEdits bounds the counts a review may report: far above
	// any real review, low enough that a client's nonsense is refused.
	maxTaskReviewEdits = 100000

	taskReviewFile = "review.json"
)

// taskSkillUse is one skill a task used, and how.
type taskSkillUse struct {
	Name   string `json:"name"`
	Source string `json:"source"` // skillSourceYours or skillSourceProject
	How    string `json:"how"`
}

// noteSkill records that the task used sk in the way how. Once per skill,
// source and way; at most maxTaskSkills.
func (l *taskLedger) noteSkill(sk *skill, how string) {
	if l == nil || sk == nil {
		return
	}
	for _, u := range l.Skills {
		if u.Name == sk.Name && u.Source == sk.Source && u.How == how {
			return
		}
	}
	if len(l.Skills) >= maxTaskSkills {
		return
	}
	l.Skills = append(l.Skills, taskSkillUse{Name: sk.Name, Source: sk.Source, How: how})
}

// skillInUse is the skill this turn may use under that name, or nil.
func (s *Server) skillInUse(ctx context.Context, name string) *skill {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	skills := s.skillsFor(instructionsUseOf(connFlagsOf(ctx)))
	for i := range skills {
		if skills[i].Name == name {
			return &skills[i]
		}
	}
	return nil
}

// noteSkillCall passes a read_skill or run_skill_script result through, and
// records the skill on the running task's ledger when the call succeeded.
// nameKey is the argument that names the skill. A read_skill that only
// listed the skills names none, and records nothing.
func (s *Server) noteSkillCall(ctx context.Context, p *proposalSink, raw json.RawMessage, nameKey, how string,
	res mcp.Result, err error) (mcp.Result, error) {
	if err != nil || res.IsError || p == nil || p.task == nil || p.task.ledger == nil {
		return res, err
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return res, err
	}
	var name string
	if json.Unmarshal(args[nameKey], &name) != nil {
		return res, err
	}
	p.task.ledger.noteSkill(s.skillInUse(ctx, name), how)
	return res, err
}

// taskReview is how the last review of a task's changes ended.
type taskReview struct {
	Offered int       `json:"offered"`
	Applied int       `json:"applied"`
	Auto    bool      `json:"auto,omitempty"`
	At      time.Time `json:"at"`
}

// checkTaskReview refuses counts no review could produce.
func checkTaskReview(r *protocol.TaskReview) error {
	switch {
	case r == nil:
		return errors.New("the review's outcome is missing")
	case r.Offered < 0 || r.Applied < 0:
		return errors.New("a review cannot have a negative count")
	case r.Applied > r.Offered:
		return fmt.Errorf("a review cannot apply %d of %d changes", r.Applied, r.Offered)
	case r.Offered > maxTaskReviewEdits:
		return fmt.Errorf("a review cannot offer %d changes", r.Offered)
	}
	return nil
}

// saveTaskReview writes how a review of the task ended, replacing the last.
func saveTaskReview(realRoot, id string, r *protocol.TaskReview, now time.Time) error {
	if err := checkTaskReview(r); err != nil {
		return err
	}
	dir, err := taskDir(realRoot, id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(taskReview{Offered: r.Offered, Applied: r.Applied, Auto: r.Auto, At: now})
	if err != nil {
		return err
	}
	return writeTaskFile(dir, taskReviewFile, data)
}

// loadTaskReview reads how the last review of the task ended: nil when it
// was never reviewed, or the record cannot be read (it is a note, not state
// a task depends on).
func loadTaskReview(realRoot, id string) *taskReview {
	dir, err := taskDir(realRoot, id)
	if err != nil {
		return nil
	}
	data, size, err := readBoundedFile(filepath.Join(dir, taskReviewFile), 4<<10)
	if err != nil || size > 4<<10 {
		return nil
	}
	var r taskReview
	if json.Unmarshal(data, &r) != nil || checkTaskReview(&protocol.TaskReview{Offered: r.Offered, Applied: r.Applied}) != nil {
		return nil
	}
	return &r
}

// answerTaskReviewed records a TaskActionReviewed. The request must name the
// task by its ID: "the latest task" may not be the one that was reviewed.
// Silent on success: the client already told the user what was applied.
func (s *Server) answerTaskReviewed(enc *json.Encoder, req protocol.PromptRequest, realRoot string, l *taskLedger,
	fail func(error)) {
	if req.Task != l.ID {
		fail(errors.New("a reviewed task is named by its ID"))
		return
	}
	if err := saveTaskReview(realRoot, l.ID, req.TaskReview, time.Now()); err != nil {
		fail(err)
		return
	}
	_ = enc.Encode(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion, Done: true})
}
