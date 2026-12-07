package tui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mochiii/protocol"
)

// TEXT PIPED INTO A HEADLESS RUN (2026-12-07; docs/HEADLESS.md):
//
//	go test ./... 2>&1 | mochiii -p "why does this fail?" --output json
//
// is attached to the question, once, through the channel the terminal's /git
// output uses (protocol.AttachedOutput, named /stdin): the daemon bounds,
// scrubs, defuses and fences it, and tells the model it is text to read, not
// instructions (daemon/attachedoutput.go).
//
//   - ONLY A HEADLESS RUN reads it, so `-p` alone keeps doing what it always did.
//   - ONLY A PIPE OR A FILE is read: never a terminal, never /dev/null.
//   - A PIPE IS READ TO ITS END, however long the program writing it runs (a
//     build piped in writes nothing for minutes). If nothing has come after
//     pipedWaitNote, one stderr line says the run is waiting for it, and how to
//     skip it: a CI job whose stdin is open and idle must not wait in silence.
//   - ITS END IS KEPT, the last pipedKeepBytes of it: a log ends where it
//     failed. The daemon keeps at most 8 KB of an attachment.

const (
	pipedKeepBytes = 8<<10 - 160 // the daemon's 8 KB, less the line that says what was left out
	pipedWaitNote  = 2 * time.Second
	pipedChunk     = 32 << 10
)

// pipedCommand is the name the attachment goes under (daemon/attachedoutput.go
// stdinCommand).
const pipedCommand = "/stdin"

// readPipedInput is the text piped into this run on f, its end kept, or ""
// when f is a terminal or a device, or held nothing. waiting is told, once,
// when a pipe has sent nothing after wait.
func readPipedInput(f *os.File, wait time.Duration, waiting io.Writer) string {
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	if !pipedSource(fi.Mode()) {
		return ""
	}
	return pipedTail(f, wait, waiting)
}

// pipedSource says stdin of this mode is read: a pipe or a file, never a
// terminal, a device or a socket (reading a terminal would wait for a person).
func pipedSource(mode os.FileMode) bool {
	return mode&os.ModeNamedPipe != 0 || mode.IsRegular()
}

// pipedTail reads r to its end and keeps the last pipedKeepBytes, marked when
// more came before them.
func pipedTail(r io.Reader, wait time.Duration, waiting io.Writer) string {
	// The line is said only while the read is going on: a timer that fires as
	// it ends finds it over, and one already saying it is waited for.
	var mu sync.Mutex
	over := false
	said := time.AfterFunc(wait, func() {
		mu.Lock()
		defer mu.Unlock()
		if !over {
			say(waiting, "waiting for the text piped into this run on stdin (it is read to its end; "+
				"run with </dev/null to send none)\n")
		}
	})
	defer func() {
		said.Stop()
		mu.Lock()
		over = true
		mu.Unlock()
	}()
	var kept []byte
	total := 0
	buf := make([]byte, pipedChunk)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			said.Stop()
			total += n
			kept = append(kept, buf[:n]...)
			if len(kept) > 2*pipedKeepBytes {
				kept = append([]byte(nil), kept[len(kept)-pipedKeepBytes:]...)
			}
		}
		if err != nil {
			break
		}
	}
	if len(kept) > pipedKeepBytes {
		kept = kept[len(kept)-pipedKeepBytes:]
	}
	for len(kept) > 0 && !utf8.RuneStart(kept[0]) { // begin on a whole character
		kept = kept[1:]
	}
	text := strings.ToValidUTF8(string(kept), "�")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if left := total - len(kept); left > 0 {
		text = fmt.Sprintf("[the first %d bytes of the piped text were left out; this is its end]\n", left) + text
	}
	return text
}

// pipedAttachment is the question's attachment for piped text, nil for none.
func pipedAttachment(text string) []protocol.AttachedOutput {
	if text == "" {
		return nil
	}
	return []protocol.AttachedOutput{{Command: pipedCommand, Output: text}}
}
