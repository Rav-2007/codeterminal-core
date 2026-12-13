package tui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/protocol"
)

// FILES AND PICTURES IN AN UNATTENDED RUN (headlessattach.go).

// runAsking is runInto with the question given.
func runAsking(t *testing.T, root, prompt string, o headlessOptions) (int, headlessResult, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runHeadless(prompt, o, root, oneShotIO{out: &out, err: &errOut})
	var res headlessResult
	if o.output == "json" {
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("the json output does not decode: %v\n%s", err, out.String())
		}
	}
	return code, res, errOut.String()
}

// aRunThatReportsWhatItAttached is a turn whose daemon says what it did with
// each attachment, then answers.
func aRunThatReportsWhatItAttached(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
	_ = enc.Encode(protocol.TokenResponse{TokenExtras: protocol.TokenExtras{Attached: []protocol.AttachedFile{
		{Path: "app/a.go", Lines: "1-3", Bytes: 2048},
		{Path: ".env", Refused: "it looks like a secrets file"},
		{Kind: protocol.AttachedKindImage, Path: "shot.png", Lines: "10×10", Bytes: 900},
	}}})
	_ = enc.Encode(protocol.TokenResponse{Token: "It retries once."})
	_ = enc.Encode(protocol.TokenResponse{Done: true})
}

func hlPicture(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("\x89PNG\r\n\x1a\nnot really"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// --image IS CHECKED BEFORE ANYTHING IS SENT: at most four, a picture's ending,
// a file that is there; a relative path is the script's own folder's, and ~ is
// the home folder.
//
// Neuter checks: drop the maxImageChips check; drop the imageExts check; drop
// filepath.Abs (the relative path goes as typed).
func TestImageFlagsAreChecked(t *testing.T) {
	dir := realTempDir(t)
	shot := hlPicture(t, dir, "shot.png")
	parse := func(paths ...string) (headlessOptions, error) {
		return parseHeadlessFlags(headlessFlags{images: &paths})
	}
	if o, err := parse(shot); err != nil || len(o.images) != 1 || o.images[0] != shot {
		t.Errorf("one picture: %v %v", o.images, err)
	}
	if _, err := parse(shot, shot, shot, shot, shot); err == nil || !strings.Contains(err.Error(), "at most 4") {
		t.Errorf("five pictures: %v", err)
	}
	writeTempFile(t, dir, "notes.txt", "x")
	if _, err := parse(filepath.Join(dir, "notes.txt")); err == nil || !strings.Contains(err.Error(), "is not a picture") {
		t.Errorf("a text file: %v", err)
	}
	if _, err := parse(filepath.Join(dir, "gone.png")); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("a missing file: %v", err)
	}
	t.Chdir(dir)
	if o, err := parse("shot.png"); err != nil || len(o.images) != 1 || o.images[0] != shot {
		t.Errorf("a relative path: %v %v, want %s", o.images, err, shot)
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if o, err := parse("~/shot.png"); err != nil || len(o.images) != 1 || o.images[0] != shot {
		t.Errorf("~/shot.png: %v %v, want %s", o.images, err, shot)
	}
	if !(headlessFlags{images: &[]string{shot}}).any() {
		t.Error("--image alone does not make the run headless")
	}
}

// THE QUESTION CARRIES ITS @names AND --image's PICTURES, AND THE RUN SAYS WHAT
// THE DAEMON DID WITH EACH: in the json, and on stderr in text.
//
// Neuter checks: send pipedAttachment alone (the names and pictures are not
// sent); drop the tok.Attached loop (the json's "attached" is empty).
func TestAHeadlessRunAttachesFilesAndPictures(t *testing.T) {
	root := realTempDir(t)
	shot := hlPicture(t, realTempDir(t), "shot.png")
	features := []string{protocol.FeatureUnattended, protocol.FeatureAttachedOutput, protocol.FeatureAttachedFiles, protocol.FeatureAttachedImages}
	_, req := headlessDaemon(t, features, aRunThatReportsWhatItAttached)
	o, err := parseHeadlessFlags(headlessFlags{output: "json", images: &[]string{shot}})
	if err != nil {
		t.Fatal(err)
	}
	code, res, _ := runAsking(t, root, "why does @app/a.go:1-3 give up, and what is in @.env", o)

	p := <-req
	var kinds []string
	for _, a := range p.Attached {
		kinds = append(kinds, a.Kind+" "+a.Path+":"+a.Lines)
	}
	want := []string{"file app/a.go:1-3", "file .env:", "image " + shot + ":"}
	if strings.Join(kinds, " | ") != strings.Join(want, " | ") {
		t.Errorf("the question carried %q, want %q", kinds, want)
	}
	if code != exitDone || res.Result != "It retries once." {
		t.Errorf("exit %d, result %q", code, res.Result)
	}
	if len(res.Attached) != 3 || res.Attached[1].Refused != "it looks like a secrets file" ||
		res.Attached[2].Kind != protocol.AttachedKindImage || res.Attached[0].Bytes != 2048 {
		t.Errorf("attached %+v", res.Attached)
	}

	// Text: the same report, a line each, on stderr.
	headlessDaemon(t, features, aRunThatReportsWhatItAttached)
	o.output = "text"
	_, _, stderr := runAsking(t, root, "why does @app/a.go:1-3 give up, and what is in @.env", o)
	for _, line := range []string{"↳ @app/a.go lines 1-3 · 2 KB attached", "↳ @.env not attached: it looks like a secrets file", "↳ image shot.png · 10×10 · 900 bytes attached"} {
		if !strings.Contains(stderr, line) {
			t.Errorf("stderr lacks %q:\n%s", line, stderr)
		}
	}
}

// A RUN THAT ATTACHES NOTHING SAYS SO WITH AN EMPTY LIST, so a script can read
// "attached" without checking for it.
func TestTheJSONAlwaysHasAttached(t *testing.T) {
	headlessDaemon(t, []string{protocol.FeatureUnattended}, func(t *testing.T, dec *json.Decoder, enc *json.Encoder) {
		_ = enc.Encode(protocol.TokenResponse{Done: true})
	})
	o, _ := parseHeadlessFlags(headlessFlags{output: "json"})
	var out bytes.Buffer
	runHeadless("hello", o, realTempDir(t), oneShotIO{out: &out, err: &bytes.Buffer{}})
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &keys); err != nil {
		t.Fatal(err)
	}
	if string(keys["attached"]) != "[]" {
		t.Errorf(`"attached" is %s, want []`, keys["attached"])
	}
}

// AN OLDER DAEMON WOULD SEND THE NAMES AS TEXT AND THE PICTURES NOT AT ALL, so
// nothing is sent and the run says to restart it.
//
// Neuter check: make headlessAttachRefusal return "".
func TestAnOlderDaemonIsNotGivenAttachments(t *testing.T) {
	shot := hlPicture(t, realTempDir(t), "shot.png")
	for _, tc := range []struct {
		name, prompt string
		images       []string
		want         string
	}{
		{"an @file", "look at @app/a.go", nil, "cannot attach @files"},
		{"a picture", "what is this", []string{shot}, "cannot attach pictures"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, req := headlessDaemon(t, []string{protocol.FeatureUnattended, protocol.FeatureAttachedOutput}, func(*testing.T, *json.Decoder, *json.Encoder) {})
			o, _ := parseHeadlessFlags(headlessFlags{output: "json", images: &tc.images})
			code, res, _ := runAsking(t, realTempDir(t), tc.prompt, o)
			if code != exitError || !strings.Contains(res.Error, tc.want) {
				t.Errorf("exit %d, error %q", code, res.Error)
			}
			select {
			case p := <-req:
				t.Errorf("the question was sent: %+v", p)
			default:
			}
		})
	}
}

// A PLAIN -p ATTACHES ITS @names TOO, where the daemon can: the one-shot path
// is how most people try a question from a shell. An older daemon gets the
// question alone, as before.
//
// Neuter check: make oneShotAttached return nil.
func TestAPlainPromptAttachesItsNames(t *testing.T) {
	can := protocol.HandshakeResponse{Features: []string{protocol.FeatureAttachedFiles}}
	got := oneShotAttached(can, "what does @app/a.go:3-9 do")
	if len(got) != 1 || got[0].Kind != protocol.AttachedKindFile || got[0].Path != "app/a.go" || got[0].Lines != "3-9" {
		t.Errorf("attached %+v", got)
	}
	if got := oneShotAttached(can, "mail me@example.com"); len(got) != 0 {
		t.Errorf("an address was attached: %+v", got)
	}
	if got := oneShotAttached(protocol.HandshakeResponse{}, "what does @app/a.go do"); got != nil {
		t.Errorf("an older daemon was sent %+v", got)
	}
}
