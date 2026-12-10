//go:build !linux && !darwin

package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// WHERE JOBS DO NOT RUN YET, every jobs command says so first, and reads and
// writes nothing; help still helps.
func TestJobsSayTheyAreNotHereYet(t *testing.T) {
	var out, errOut bytes.Buffer
	env := jobsEnv{in: strings.NewReader("y\n"), out: &out, err: &errOut, terminal: true, timer: systemJobTimer(nil), now: time.Now}
	for _, args := range [][]string{nil, {"list"}, {"add", "x", "--schedule", "hourly", "-p", "x"}, {"run", "x"}, {"show", "x"}, {"remove", "x"}} {
		errOut.Reset()
		if code := jobsMain(args, env); code != exitError || !strings.Contains(errOut.String(), "Windows is next") {
			t.Errorf("%v: exit %d, %q", args, code, errOut.String())
		}
	}
	if code := jobsMain([]string{"help"}, env); code != exitDone || !strings.Contains(out.String(), "mochiii jobs") {
		t.Errorf("help: exit %d", code)
	}
	m := enterLine(newTestModel(), "/jobs")
	if last := m.turns[len(m.turns)-1]; !strings.Contains(last.text, "Windows is next") {
		t.Errorf("/jobs said %q", last.text)
	}
}
