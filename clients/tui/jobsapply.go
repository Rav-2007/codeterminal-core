package tui

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// `mochiii jobs apply <name>` (docs/SCHEDULER.md, "Applying a job's changes";
// approved by the owner 2026-12-12 from docs/SCHEDULER_NEXT_DESIGN.md).
//
// A job proposes and never writes (SCHEDULER.md rule 1). This is the review
// nobody gave at 3 a.m.: a person at a terminal reads each change the last
// run proposed and types y for the ones to write. Each yes goes through the
// edit path a headless run's --allow edit uses (editapply.PrepareEditAnywhere,
// then editapply.Apply), with one backup for the whole apply:
//
//   - a change whose search text is no longer in its file is refused for that
//     change, and nothing is written by guesswork;
//   - a change outside the project is refused, as an unattended run's always is;
//   - anything but y skips that change;
//   - a record is gone through once: when the last change has been answered,
//     the record says so, and a second apply only reports it.
//
// The exact changes come from the record's Proposals, kept by the run
// (keepProposals). The record is private (0600, in Mochiii's state folder,
// which the agent can never read or write); a change written into it by hand
// meets every check above all the same.

// jobApplied is what an apply did, kept in the run's record.
type jobApplied struct {
	At      time.Time `json:"at"`
	Written []string  `json:"written"`
	Skipped int       `json:"skipped"`
	Refused int       `json:"refused"`
	Backup  string    `json:"backup,omitempty"`
}

// keepProposals hands a job's run the exact changes the daemon proposed.
func keepProposals(o headlessOptions, proposals []protocol.EditBlockWire) {
	if o.proposals != nil {
		*o.proposals = append([]protocol.EditBlockWire(nil), proposals...)
	}
}

// jobsApply is `mochiii jobs apply <name>`.
func jobsApply(args []string, env jobsEnv) int {
	name, _, err := nameAndFlag(args, "")
	if err != nil {
		say(env.err, "mochiii jobs apply: %v\n", err)
		return exitUsage
	}
	j, err := loadJob(name)
	if err != nil {
		say(env.err, "mochiii jobs apply: %v\n", err)
		return exitError
	}
	r, ok, err := latestRun(name)
	switch {
	case err != nil:
		say(env.err, "mochiii jobs apply: %v\n", err)
		return exitError
	case !ok:
		say(env.out, "%s has not run yet: there is nothing to apply.\n", name)
		return exitDone
	case r.State == runRunning:
		say(env.err, "mochiii jobs apply: %s is still running. Apply its changes when it has ended.\n", name)
		return exitError
	case r.Applied != nil:
		say(env.out, "%s\n", appliedText(r))
		return exitDone
	case len(r.Proposals) == 0:
		if r.Result != nil && len(r.Result.Edits) > 0 {
			say(env.out, "The last run's record holds its changes only as printed diffs, from before jobs kept them exactly. Nothing can be applied from it; the next run's can be.\n")
		} else {
			say(env.out, "The last run of %s proposed no changes.\n", name)
		}
		return exitDone
	}
	if !env.terminal {
		say(env.err, "mochiii jobs apply: applying a job's changes needs you at a terminal, to type y for each one. Nothing was written.\n")
		return exitError
	}
	root, err := editapply.ResolveRealWorkspaceRoot(j.Root)
	if err != nil || root != j.Root {
		say(env.err, "mochiii jobs apply: the project folder %s is gone or has moved. Nothing was written.\n", j.Root)
		return exitError
	}

	n := len(r.Proposals)
	say(env.out, "The run of %s %s proposed %d change%s in %s.\n", name, runWhen(r, env.now()), n, plural(n), shortPath(root))
	in := bufio.NewReader(env.in) // one reader for every answer: a new one per question would lose typed-ahead lines
	done := jobApplied{Written: []string{}}
	for i, block := range blocksFromWire(r.Proposals) {
		file := sanitizeText(block.FilePath)
		say(env.out, "\n[%d/%d] %s\n%s\n", i+1, n, file, headlessDiff(block))
		// Prepared just before its answer, so a change sees the ones applied
		// before it, as the file now is.
		prepared, err := editapply.PrepareEditAnywhere(root, block)
		switch {
		case err != nil:
			say(env.out, "Not applied: %s\n", sanitizeText(err.Error()))
			done.Refused++
			continue
		case prepared.OutsideRoot != "":
			say(env.out, "Not applied: it is outside the project, which a job's change never writes.\n")
			done.Refused++
			continue
		}
		if !askYes(in, env.out, "Apply this one? [y/N] ") {
			done.Skipped++
			continue
		}
		if done.Backup == "" {
			dir, err := editapply.NewBackupSessionDir(root)
			if err != nil {
				// Before the first write: nothing was written, so the record stays open.
				say(env.err, "mochiii jobs apply: no backup could be made, so nothing was written: %v\n", err)
				return exitError
			}
			done.Backup = dir
		}
		if err := editapply.Apply(root, prepared, done.Backup); err != nil {
			say(env.out, "Not applied: %s\n", sanitizeText(err.Error()))
			done.Refused++
			continue
		}
		done.Written = append(done.Written, file)
		say(env.out, "Applied.\n")
	}
	return finishApply(name, r, done, env)
}

// finishApply records the apply in the run's record and says what it did.
func finishApply(name string, r jobRun, done jobApplied, env jobsEnv) int {
	done.At = env.now()
	r.Applied = &done
	if err := writeRun(name, r); err != nil {
		say(env.err, "mochiii jobs apply: what was applied is not recorded: %v\n", err)
	}
	say(env.out, "\n%s\n", appliedText(r))
	return exitDone
}

// appliedText says what an apply of r did.
func appliedText(r jobRun) string {
	a := r.Applied
	var b strings.Builder
	fmt.Fprintf(&b, "The changes of the run of %s were gone through on %s: %d written",
		r.Started.Local().Format("Mon 2 Jan 15:04"), a.At.Local().Format("Mon 2 Jan 15:04"), len(a.Written))
	if a.Skipped > 0 {
		fmt.Fprintf(&b, ", %d skipped", a.Skipped)
	}
	if a.Refused > 0 {
		fmt.Fprintf(&b, ", %d could not be applied", a.Refused)
	}
	b.WriteString(".")
	if a.Backup != "" {
		fmt.Fprintf(&b, "\nBackup: %s (mochiii edits undo puts the files back)", sanitizeText(a.Backup))
	}
	return b.String()
}

// applyNote is the line `jobs show --diff` ends with: how to apply the
// changes, or that they were gone through.
func applyNote(name string, r jobRun) string {
	switch {
	case r.Applied != nil:
		return "\n" + appliedText(r)
	case len(r.Proposals) > 0:
		return fmt.Sprintf("\nmochiii jobs apply %s goes through them, writing each one you say y to.", name)
	}
	return ""
}

// askYes asks question and reports whether the answer read from in is y or yes.
func askYes(in *bufio.Reader, out io.Writer, question string) bool {
	say(out, "%s", question)
	line, err := in.ReadString('\n')
	if err != nil && line == "" {
		say(out, "\n")
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
