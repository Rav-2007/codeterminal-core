package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mochiii/protocol"
)

// THE LAUNCH LINE FOR A TASK CUT OFF (taskoffer.go): what it says for each way
// a task is cut off, that what it quotes is safe text, and that only the
// launch connection asks for it.

func TestTheTaskOfferLineSaysWhatHappened(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	interrupted := &protocol.TaskOffer{ID: "20261210-100000-abcd", Mode: "fix", Goal: "make the login test pass",
		Interrupted: true, Updated: now.Add(-2 * time.Hour), Segments: 4, USD: 0.12, FilesChanged: 3}
	want := "↻ Your /fix task \"make the login test pass\" was interrupted 2h ago when Mochiii stopped" +
		" · 4 segments · $0.12 · 3 files changed\n" +
		"  /task resume carries on · /task review shows its changes · /task discard drops it"
	if got := taskOfferNote(interrupted, now); got != want {
		t.Errorf("interrupted:\n got %q\nwant %q", got, want)
	}

	stopped := &protocol.TaskOffer{ID: "20261210-100000-abcd", Mode: "debug", Goal: "why does sync hang",
		Updated: now.Add(-20 * time.Minute), Segments: 1, FilesChanged: 1}
	got := taskOfferNote(stopped, now)
	if !strings.HasPrefix(got, "↻ Your /debug task \"why does sync hang\" stopped 20m ago before it finished · 1 segment · 1 file changed\n") {
		t.Errorf("stopped: %q", got)
	}
	if strings.Contains(got, "$") {
		t.Errorf("a task that spent nothing showed a cost: %q", got)
	}
}

func TestTheTaskOfferLineQuotesOnlySafeText(t *testing.T) {
	now := time.Now()
	o := &protocol.TaskOffer{ID: "20261210-100000-abcd", Mode: "fix; rm -rf /",
		Goal:    "fix\x1b]8;;https://evil.example\x07this\x1b]8;;\x07 now\nand\tthen " + strings.Repeat("x", 200),
		Updated: now.Add(-time.Minute), Segments: 2}
	got := taskOfferNote(o, now)
	first, _, _ := strings.Cut(got, "\n")
	if strings.ContainsAny(first, "\x1b\x07\t") {
		t.Errorf("the line carries control characters: %q", first)
	}
	if !strings.HasPrefix(first, "↻ Your long task \"fix") {
		t.Errorf("a mode that is not one word was printed as a command: %q", first)
	}
	quoted := first[strings.Index(first, "\"")+1:]
	quoted = quoted[:strings.Index(quoted, "\"")]
	if n := len([]rune(quoted)); n > taskOfferGoalRunes || !strings.HasSuffix(quoted, "…") {
		t.Errorf("the goal was not shortened to %d runes: %d, %q", taskOfferGoalRunes, n, quoted)
	}
}

func TestNoTaskOfferNoLine(t *testing.T) {
	if got := taskOfferNote(nil, time.Now()); got != "" {
		t.Errorf("no offer gave %q", got)
	}
	m := newTestModel()
	before := len(m.turns)
	m.noteTaskOffer(nil, time.Now())
	if len(m.turns) != before {
		t.Error("no offer added a line")
	}
	m.noteTaskOffer(&protocol.TaskOffer{ID: "20261210-100000-abcd", Mode: "fix", Updated: time.Now(), Segments: 1}, time.Now())
	if len(m.turns) != before+1 || m.turns[len(m.turns)-1].role != roleSystem {
		t.Error("an offer did not add one system line")
	}
}

// ONLY THE LAUNCH CONNECTION ASKS. The daemon records an offer as made when a
// handshake asks for it, so a connection opened for each question that asked
// too would use the offer up before anyone saw it, and would make every
// question pay for a read of the task folder.
func TestOnlyTheLaunchConnectionAsksForATaskOffer(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "protocol.CapTaskOffer") && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				sites = append(sites, f)
				if f != "main.go" || !strings.Contains(line, `connectToDaemon("mochiii-tui"`) {
					t.Errorf("%s:%d asks for a task offer outside the launch connection: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
	if len(sites) != 1 {
		t.Errorf("CapTaskOffer is declared at %d place(s), want exactly the launch connection: %v", len(sites), sites)
	}
}
