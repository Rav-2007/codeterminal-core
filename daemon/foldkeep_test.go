package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/protocol"
)

// REWIND PAST A FOLD (foldkeep.go, rewind.go): what a fold or /compact took
// from the chat is kept, and /rewind can go back into it, word for word.

func numbered(prefix string) func(int) string {
	return func(i int) string { return fmt.Sprintf("%s %d", prefix, i) }
}

// rewindList is the fold daemon's rewind list and revision.
func rewindList(t *testing.T, d *foldDaemon) ([]protocol.RewindQuestion, string) {
	t.Helper()
	resp := askHistory(t, d.srv, protocol.HistoryRequest{Action: protocol.HistoryRewind,
		HistoryRequestExtras: protocol.HistoryRequestExtras{Rewind: &protocol.RewindRequest{List: true}}})
	if resp.Error != "" || resp.Rewind == nil {
		t.Fatalf("list: %+v", resp)
	}
	return resp.Rewind.Questions, resp.ChatRevision
}

func questionTexts(qs []protocol.RewindQuestion) []string {
	var out []string
	for _, q := range qs {
		out = append(out, q.Text)
	}
	return out
}

// rewindChat goes back to the drop-th question from the end, the chat only.
func rewindChat(t *testing.T, d *foldDaemon, drop int) protocol.HistoryResponse {
	t.Helper()
	qs, rev := rewindList(t, d)
	if drop > len(qs) {
		t.Fatalf("only %d questions listed: %q", len(qs), questionTexts(qs))
	}
	return askHistory(t, d.srv, protocol.HistoryRequest{Action: protocol.HistoryRewind,
		HistoryRequestExtras: protocol.HistoryRequestExtras{Rewind: &protocol.RewindRequest{
			Drop: drop, Question: qs[drop-1].Text, Revision: rev, Chat: true}}})
}

func foldChatContents(t *testing.T, d *foldDaemon, sc chatScope) []string {
	t.Helper()
	turns, err := d.srv.memory.LoadAllTurns(context.Background(), sc)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range turns {
		out = append(out, x.Content)
	}
	return out
}

func foldedFileOf(t *testing.T, sc chatScope) string {
	t.Helper()
	p, err := foldedPath(sc)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A FOLD KEEPS WHAT IT FOLDED, and rewind lists and goes back past it: the
// chat is the messages before the question, word for word, and the summary is
// gone, as is the file -- nothing is folded now.
//
// Neuter checks: drop keepFoldedRows from foldChat; list only rewindQuestions;
// drop the intoFolded branch of handleRewind.
func TestRewindGoesBackPastAFold(t *testing.T) {
	d := newFoldDaemon(t)
	sc := storeChat(t, d, 6, numbered("question"), numbered("answer"))
	before := foldChatContents(t, d, sc)
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	if got := foldChatContents(t, d, sc); !strings.HasPrefix(got[0], continuingPrefix) || len(got) != 6 {
		t.Fatalf("the fold did not leave a summary and 4 messages: %q", got)
	}
	qs, _ := rewindList(t, d)
	want := []string{"question 6", "question 5", "question 4", "question 3", "question 2", "question 1"}
	if got := questionTexts(qs); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the list is %q, want every question newest first", got)
	}

	resp := rewindChat(t, d, 5) // to before "question 2"
	if resp.Error != "" || resp.Rewind == nil {
		t.Fatalf("rewind: %+v", resp)
	}
	if got := foldChatContents(t, d, sc); strings.Join(got, "|") != strings.Join(before[:2], "|") {
		t.Errorf("the chat is %q, want the first exchange word for word", got)
	}
	if resp.Rewind.Removed != 10 {
		t.Errorf("removed %d messages, want 10", resp.Rewind.Removed)
	}
	if _, err := os.Stat(foldedFileOf(t, sc)); !os.IsNotExist(err) {
		t.Errorf("the folded messages' file stayed after the chat took them back: %v", err)
	}
}

// THE FIRST QUESTION AFTER THE SUMMARY is a way back too: the chat before it
// is every folded message, and no summary.
//
// Neuter check: drop the cut == 2 case of rewindIntoFolded.
func TestRewindToTheFirstQuestionAfterAFold(t *testing.T) {
	d := newFoldDaemon(t)
	sc := storeChat(t, d, 6, numbered("question"), numbered("answer"))
	before := foldChatContents(t, d, sc)
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	if resp := rewindChat(t, d, 2); resp.Error != "" { // to before "question 5"
		t.Fatalf("rewind: %s", resp.Error)
	}
	if got := foldChatContents(t, d, sc); strings.Join(got, "|") != strings.Join(before[:8], "|") {
		t.Errorf("the chat is %q, want the eight folded messages and no summary", got)
	}
}

// A REWIND AFTER THE FOLD leaves the fold and what it kept: the questions
// before it are still listed.
func TestARewindAfterTheFoldKeepsTheFolded(t *testing.T) {
	d := newFoldDaemon(t)
	_ = storeChat(t, d, 6, numbered("question"), numbered("answer"))
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	if resp := rewindChat(t, d, 1); resp.Error != "" { // to before "question 6"
		t.Fatalf("rewind: %s", resp.Error)
	}
	if qs, _ := rewindList(t, d); len(qs) != 5 || qs[4].Text != "question 1" {
		t.Errorf("after a rewind within the chat, the list is %q", questionTexts(qs))
	}
}

// A SECOND FOLD APPENDS: every folded question is listed, in order, and the
// chat goes back to before any of them.
//
// Neuter check: make keepFolded start the file again every time.
func TestASecondFoldAppends(t *testing.T) {
	d := newFoldDaemon(t)
	sc := storeChat(t, d, 6, numbered("question"), numbered("answer"))
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	for i := 7; i <= 10; i++ {
		_ = d.srv.memory.AppendTurn(context.Background(), sc, "user", fmt.Sprintf("question %d", i))
		_ = d.srv.memory.AppendTurn(context.Background(), sc, "assistant", fmt.Sprintf("answer %d", i))
	}
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	qs, _ := rewindList(t, d)
	if len(qs) != 10 || qs[0].Text != "question 10" || qs[9].Text != "question 1" {
		t.Fatalf("after two folds the list is %q", questionTexts(qs))
	}
	if resp := rewindChat(t, d, 9); resp.Error != "" { // to before "question 2"
		t.Fatalf("rewind: %s", resp.Error)
	}
	if got := foldChatContents(t, d, sc); strings.Join(got, "|") != "question 1|answer 1" {
		t.Errorf("the chat is %q, want the first exchange", got)
	}
}

// /compact KEEPS WHAT IT SUMMARISED too.
//
// Neuter check: drop keepFoldedRows from compactChat.
func TestRewindGoesBackPastACompact(t *testing.T) {
	d := newFoldDaemon(t)
	for i := 1; i <= 6; i++ {
		appendExchange(t, d.srv.memory, d.srv.workspace, fmt.Sprintf("q%d", i), fmt.Sprintf("a%d", i))
	}
	if resp := askHistory(t, d.srv, protocol.HistoryRequest{Action: protocol.HistoryCompact}); resp.Error != "" {
		t.Fatalf("compact: %s", resp.Error)
	}
	qs, _ := rewindList(t, d)
	if len(qs) != 6 || qs[5].Text != "q1" {
		t.Fatalf("after /compact the list is %q", questionTexts(qs))
	}
}

// CLEARING THE CHAT REMOVES WHAT ITS FOLDS KEPT; so does resuming another.
//
// Neuter checks: drop dropFolded from resetPersistedHistory; from resumeChat.
func TestTheFoldedGoWithTheChat(t *testing.T) {
	d := newFoldDaemon(t)
	sc := storeChat(t, d, 6, numbered("question"), numbered("answer"))
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	path := foldedFileOf(t, sc)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the fold kept nothing: %v", err)
	}
	saved := saveNow(t, d.srv, "") // a saved chat to resume: its own front is its own
	if resp := askHistory(t, d.srv, protocol.HistoryRequest{Action: protocol.HistoryResume, ID: saved.Entry.ID}); resp.Error != "" {
		t.Fatalf("resume: %s", resp.Error)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("resuming another chat left the folded messages: %v", err)
	}

	for i := 7; i <= 10; i++ {
		_ = d.srv.memory.AppendTurn(context.Background(), sc, "user", fmt.Sprintf("question %d", i))
		_ = d.srv.memory.AppendTurn(context.Background(), sc, "assistant", fmt.Sprintf("answer %d", i))
	}
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the second fold kept nothing: %v", err)
	}
	d.srv.resetPersistedHistory(sc)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("clearing the chat left the folded messages: %v", err)
	}
}

// ONE WINDOW NEVER READS ANOTHER'S: the file is named by the whole scope, and
// read only while it joins the chat it is read for.
//
// Neuter checks: name the file by the workspace alone; drop the joins check.
func TestAFoldedFileIsReadOnlyForItsOwnChat(t *testing.T) {
	d := newFoldDaemon(t)
	a, b := d.srv.scope(windowCtx("aaaa1111")), d.srv.scope(windowCtx("bbbb2222"))
	at := "2026-12-11T10:00:00Z"
	folded := []storedTurn{{Role: "user", Content: "secret plan of window A", CreatedAt: at}, {Role: "assistant", Content: "ok", CreatedAt: at}}
	next := storedTurn{Role: "user", Content: "kept", CreatedAt: "2026-12-11T10:01:00Z"}
	if err := keepFolded(a, folded, next); err != nil {
		t.Fatal(err)
	}
	chat := []storedRow{
		{storedTurn: storedTurn{Role: "user", Content: continuingPrefix + "x"}},
		{storedTurn: storedTurn{Role: "assistant", Content: foldSummaryLead + "\n\nsummary"}},
		{storedTurn: next},
	}
	if got := d.srv.foldedFor(a, chat); len(got) != 2 {
		t.Fatalf("window A did not read its own: %+v", got)
	}
	if got := d.srv.foldedFor(b, chat); got != nil {
		t.Errorf("window B read window A's folded messages: %+v", got)
	}
	other := append([]storedRow(nil), chat...)
	other[2].Content = "another chat's first kept message"
	if got := d.srv.foldedFor(a, other); got != nil {
		t.Errorf("a file read for a chat it does not join: %+v", got)
	}
}

// A CORRUPT FILE IS IGNORED, said in the log, and rewind stops at the fold
// as it did before. The header in the bad cases joins the chat, so each one
// is refused by what is wrong with it and nothing else.
//
// Neuter checks: drop readFolded's role check; its header check.
func TestACorruptFoldedFileIsIgnored(t *testing.T) {
	d := newFoldDaemon(t)
	sc := storeChat(t, d, 6, numbered("question"), numbered("answer"))
	if _, err := foldNow(t, d); err != nil {
		t.Fatal(err)
	}
	rows, err := d.srv.memory.turnRows(context.Background(), sc)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := json.Marshal(foldedHeaderFor(rows[2].storedTurn))
	for name, body := range map[string][]byte{
		"not gzip":  []byte("question 1\nanswer 1\n"),
		"no header": gzipped(t, `{"Role":"user","Content":"question 1","CreatedAt":""}`+"\n"),
		"bad role": gzipped(t, string(head)+"\n"+`{"Role":"system","Content":"x","CreatedAt":""}`+"\n"+
			`{"Role":"user","Content":"question 1","CreatedAt":""}`+"\n"),
		"not a row":   gzipped(t, string(head)+"\n"+`["question 1"]`+"\n"),
		"old version": gzipped(t, strings.Replace(string(head), `"v":1`, `"v":9`, 1)+"\n"+`{"Role":"user","Content":"question 1","CreatedAt":""}`+"\n"),
	} {
		if err := os.WriteFile(foldedFileOf(t, sc), body, 0o600); err != nil {
			t.Fatal(err)
		}
		if qs, _ := rewindList(t, d); len(qs) != 2 {
			t.Errorf("%s: the list reached into a corrupt file: %q", name, questionTexts(qs))
		}
	}
	// And the same header with a good row is read: the cases above failed on
	// what was wrong with them.
	if err := os.WriteFile(foldedFileOf(t, sc), gzipped(t, string(head)+"\n"+`{"Role":"user","Content":"question 1","CreatedAt":""}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if qs, _ := rewindList(t, d); len(qs) != 3 {
		t.Errorf("a good file was not read: %q", questionTexts(qs))
	}
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// THE BOUNDS: at most maxFoldedRows messages, and maxFoldedBytes packed; the
// oldest go first, whole questions at a time.
//
// Neuter checks: drop the row bound; drop the byte bound.
func TestTheFoldedFileIsBounded(t *testing.T) {
	rows := make([]storedTurn, 0, maxFoldedRows+200)
	for i := 0; len(rows) < maxFoldedRows+200; i++ {
		rows = append(rows, storedTurn{Role: "user", Content: fmt.Sprintf("q%d", i)}, storedTurn{Role: "assistant", Content: "a"})
	}
	data, err := encodeFolded(rows, storedTurn{Role: "user", Content: "next"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "f.jsonl.gz")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err := readFolded(p)
	if err != nil || len(got) > maxFoldedRows || got[0].Role != "user" || got[len(got)-1].Content != "a" {
		t.Fatalf("row bound: %d rows, first %+v, err %v", len(got), got[0], err)
	}

	big := make([]storedTurn, 0, 1200)
	noise := make([]byte, 24<<10)
	for len(big) < 1200 {
		_, _ = rand.Read(noise)
		big = append(big, storedTurn{Role: "user", Content: base64.StdEncoding.EncodeToString(noise)}, storedTurn{Role: "assistant", Content: "a"})
	}
	data, err = encodeFolded(big, storedTurn{Role: "user", Content: "next"})
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > maxFoldedBytes {
		t.Errorf("the file is %d bytes packed, over %d", len(data), maxFoldedBytes)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _, err := readFolded(p); err != nil || len(got) == 0 || got[0].Role != "user" {
		t.Errorf("the byte-bounded file does not read back from a question: %d rows, %v", len(got), err)
	}
}

// THE FILES GO BACK TO THE QUESTION TOO: a rewind past a fold takes back what
// changed since the exchange before the chosen question -- found among the
// folded messages -- and nothing from before it.
//
// Neuter check: drop the folded case of handleRewind's since.
func TestRewindPastAFoldPutsBackOnlyLaterFiles(t *testing.T) {
	f := newRewindFixture(t)
	for _, name := range []string{"zero.txt", "one.txt", "two.txt"} {
		f.write(t, name, name)
	}
	del := func(path string) {
		raw, _ := json.Marshal(map[string]string{"path": path})
		if res, err := f.srv.builtinDelete(f.ctx, raw, nil); err != nil || res.IsError {
			t.Fatalf("delete %s: %+v %v", path, res, err)
		}
	}
	del("zero.txt")
	f.exchange(t, "q1")
	del("one.txt")
	f.exchange(t, "q2")
	del("two.txt")
	f.exchange(t, "q3")
	f.exchange(t, "q4")
	// The fold, as foldChat writes it: a summary pair, the newest two
	// exchanges, and the rest kept beside the chat.
	sc := f.srv.scope(f.ctx)
	stored, err := f.srv.memory.LoadAllTurns(f.ctx, sc)
	if err != nil || len(stored) != 8 {
		t.Fatalf("stored %d turns: %v", len(stored), err)
	}
	pair := []storedTurn{{Role: "user", Content: continuingPrefix + "q1"}, {Role: "assistant", Content: foldSummaryLead + "\n\nsummary"}}
	if err := f.srv.memory.ReplaceWorkspace(f.ctx, sc, append(pair, stored[4:]...)); err != nil {
		t.Fatal(err)
	}
	if err := keepFolded(sc, stored[:4], stored[4]); err != nil {
		t.Fatal(err)
	}
	resp := f.back(t, 3, true, true) // to before q2
	if resp.Error != "" || resp.Rewind == nil {
		t.Fatalf("rewind: %+v", resp)
	}
	if got := strings.Join(resp.Rewind.Undeleted, ","); got != "two.txt,one.txt" && got != "one.txt,two.txt" {
		t.Errorf("put back %q, want one.txt and two.txt", got)
	}
	if _, err := os.Stat(filepath.Join(f.project, "zero.txt")); !os.IsNotExist(err) {
		t.Error("zero.txt came back: it was deleted before q1 was answered")
	}
	if got := f.stored(t); strings.Join(got, "|") != "q1|answer to q1" {
		t.Errorf("the chat is %q", got)
	}
}
