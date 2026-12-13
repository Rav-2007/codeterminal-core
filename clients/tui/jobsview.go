package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// A JOB'S RUNS, SAID IN THE CHAT (docs/SCHEDULER.md).
//
// At launch, one line per job of THIS project whose newest run in the last
// week has not been shown yet, at most three, then "and N more"; a second
// launch shows none of them again (jobs/<name>/seen). /jobs lists the
// project's jobs and their last runs, and /jobs <name> shows the last run's
// answer, plain, as /history shows a saved chat. Everything a run wrote is
// read back from a file, so it is sanitised before it reaches the terminal.

// The launch's bounds.
const (
	jobLaunchMax    = 3
	jobLaunchWindow = 7 * 24 * time.Hour
)

// noteAtLaunch adds the launch's lines: a long task that was cut off
// (taskoffer.go), then this project's job runs not shown yet.
func (m *chatModel) noteAtLaunch(o *protocol.TaskOffer, now time.Time) {
	m.noteTaskOffer(o, now)
	if note := jobRunsNote(m.workspaceRoot, now); note != "" {
		m.appendTurn(turn{role: roleSystem, text: note})
	}
}

// jobRunsNote is the launch's lines for root's job runs, and marks them
// shown; "" for none.
func jobRunsNote(root string, now time.Time) string {
	jobs, _, err := listJobs()
	if err != nil || root == "" {
		return ""
	}
	var news []jobRun
	for _, j := range jobs {
		if j.Root != root {
			continue
		}
		r, ok, err := latestRun(j.Name)
		if err != nil || !ok || r.State == runRunning || r.Stamp <= seenStamp(j.Name) || now.Sub(r.Started) > jobLaunchWindow {
			continue
		}
		news = append(news, r)
	}
	if len(news) == 0 {
		return ""
	}
	slices.SortFunc(news, func(a, b jobRun) int { return strings.Compare(b.Stamp, a.Stamp) })
	var lines []string
	for i, r := range news {
		_ = markSeen(r.Job, r.Stamp) // a mark that fails shows the line again next time
		if i < jobLaunchMax {
			lines = append(lines, jobRunLaunchLine(r, now))
		}
	}
	if extra := len(news) - jobLaunchMax; extra > 0 {
		lines = append(lines, fmt.Sprintf("◷ and %d more: /jobs", extra))
	}
	return strings.Join(lines, "\n")
}

// jobRunLaunchLine is one job's launch line, and the command that shows more.
func jobRunLaunchLine(r jobRun, now time.Time) string {
	when := runWhen(r, now)
	show := "/jobs " + r.Job + " shows its answer"
	var head string
	switch r.State {
	case runDone:
		head = "ran " + when + ": done" + usageNote(r)
	case runIncomplete:
		head = "ran " + when + " and ended early: " + recordLine(r.Why) + usageNote(r)
	case runStopped:
		head = "stopped " + when + " before asking the model: " + recordLine(r.Why)
		show = "/jobs " + r.Job + " shows the record"
		if r.Result != nil && r.Result.Stop == "error:no_key" {
			show = "mochiii connect stores one where jobs find it · " + show
		}
	case runFailed:
		head = "failed " + when + ": " + recordLine(r.Why)
		show = "/jobs " + r.Job + " shows the record"
	case runSkipped:
		head = "was skipped " + when + ": " + recordLine(r.Why)
		show = "/jobs " + r.Job + " shows the record"
	default: // interrupted
		head = "was interrupted " + when + ": " + recordLine(r.Why)
		show = "/jobs " + r.Job + " shows the record"
	}
	return "◷ Job " + r.Job + " " + head + "\n  " + show
}

// runWhen is when a run ended (or started, while it has not), as the chat says
// a time.
func runWhen(r jobRun, now time.Time) string {
	t := r.Started
	if r.Ended != nil {
		t = *r.Ended
	}
	return chatWhen(protocol.HistoryEntry{Ended: t.Format(time.RFC3339)}, now)
}

// usageNote is " · 41k tokens · $0.02" for a run that asked the model, "" for
// one that did not.
func usageNote(r jobRun) string {
	if r.Result == nil {
		return ""
	}
	u := r.Result.Usage
	tokens := u.PromptTokens + u.CompletionTokens
	if tokens == 0 && u.CostUSD == 0 {
		return ""
	}
	s := " · " + tokenCount(tokens) + " tokens"
	if u.CostUSD > 0 {
		s += fmt.Sprintf(" · $%.2f", u.CostUSD)
		if u.CostMissing {
			s += "+"
		}
	}
	return s
}

// tokenCount is 812, 41k or 1.2M.
func tokenCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// runSummary is a run's state in a few words: "done · 41k tokens · $0.02".
func runSummary(r jobRun) string {
	switch r.State {
	case runDone:
		return "done" + usageNote(r)
	case runIncomplete:
		return "ended early, " + recordLine(r.Why) + usageNote(r)
	case runStopped:
		return "stopped before asking the model: " + recordLine(r.Why)
	case runRunning:
		return "running"
	}
	return r.State + ": " + recordLine(r.Why)
}

// shortPath is path with the home folder written ~.
func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// --- /jobs in the chat --------------------------------------------------------

// jobsCommand is /jobs [name].
func (m chatModel) jobsCommand(args string) (tea.Model, tea.Cmd) {
	if !jobsOnThisSystem {
		return m.sayLocally("jobs: " + errJobsNotHere.Error())
	}
	if name := strings.TrimSpace(args); name != "" {
		return m.sayLocally(jobShowText(name, false, time.Now()))
	}
	return m.sayLocally(projectJobsText(m.workspaceRoot, time.Now()))
}

// projectJobsText is /jobs: this project's jobs and their last runs.
func projectJobsText(root string, now time.Time) string {
	jobs, _, err := listJobs()
	if err != nil {
		return "jobs: " + err.Error()
	}
	var b strings.Builder
	others := 0
	for _, j := range jobs {
		if j.Root != root {
			others++
			continue
		}
		s, _ := parseSchedule(j.Schedule) // checked when the job was read
		fmt.Fprintf(&b, "%s  %s · next %s\n", j.Name, s.describe(), s.next(now).Format("Mon 2 Jan 15:04"))
		if r, ok, err := latestRun(j.Name); err == nil && ok {
			fmt.Fprintf(&b, "    last run %s: %s\n", runWhen(r, now), runSummary(r))
		} else {
			b.WriteString("    no run yet\n")
		}
	}
	if b.Len() == 0 {
		b.WriteString("This project has no scheduled jobs. In a terminal, mochiii jobs add <name> --schedule \"weekdays 09:00\" -p \"...\" adds one (docs/SCHEDULER.md).\n")
	} else {
		b.WriteString("/jobs <name> shows a job's last answer.\n")
	}
	if others > 0 {
		fmt.Fprintf(&b, "%d more in other projects: mochiii jobs lists them.\n", others)
	}
	return strings.TrimRight(b.String(), "\n")
}

// jobShowText is a job's last run: what happened, and its answer, or with
// diff its proposed changes.
func jobShowText(name string, diff bool, now time.Time) string {
	j, err := loadJob(name)
	if err != nil {
		return "jobs: " + err.Error()
	}
	r, skips, ok, err := lastRunAndSkips(name)
	if err != nil {
		return "jobs: " + err.Error()
	}
	s, _ := parseSchedule(j.Schedule)
	if !ok {
		return fmt.Sprintf("%s has not run yet (next: %s).", name, s.next(now).Format("Mon 2 Jan 15:04"))
	}
	var b strings.Builder
	by := "by the timer"
	if r.By == jobByYou {
		by = "by you"
	}
	fmt.Fprintf(&b, "%s ran %s %s: %s", name, runWhen(r, now), by, runSummary(r))
	if r.Ended != nil {
		fmt.Fprintf(&b, " · %s", r.Ended.Sub(r.Started).Round(time.Second))
	}
	if skips > 0 {
		fmt.Fprintf(&b, "\n(%d later run%s skipped: a run was still going)", skips, plural(skips))
	}
	b.WriteString("\n")
	if r.Result == nil {
		return strings.TrimRight(b.String(), "\n")
	}
	if diff {
		if len(r.Result.Edits) == 0 {
			b.WriteString("\nIt proposed no changes.")
		}
		for _, e := range r.Result.Edits {
			fmt.Fprintf(&b, "\n--- %s\n%s\n", sanitizeText(e.File), sanitizeText(e.Diff))
		}
		b.WriteString(applyNote(name, r)) // jobsapply.go
		return strings.TrimRight(b.String(), "\n")
	}
	if answer := strings.TrimSpace(sanitizeText(r.Result.Result)); answer != "" {
		b.WriteString("\n" + clipRunes(answer, historyAnswerRunes) + "\n")
	}
	if n := len(r.Result.Edits); n > 0 {
		fmt.Fprintf(&b, "\n(%d proposed change%s, not written: mochiii jobs show %s --diff)", n, plural(n), name)
	}
	if n := len(r.Result.Denied); n > 0 {
		fmt.Fprintf(&b, "\n(%d request%s refused; the first needs %s)", n, plural(n), sanitizeText(r.Result.Denied[0].Needs))
	}
	return strings.TrimRight(b.String(), "\n")
}
