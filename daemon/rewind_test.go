package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// REWIND (rewind.go): the chat goes back to before a question, and so do the
// files its answers changed.

type rewindFixture struct {
	srv     *Server
	project string
	ctx     context.Context // a terminal window's connection
}

func newRewindFixture(t *testing.T) *rewindFixture {
	t.Helper()
	_, project := homeAndProject(t)
	real, err := editapply.ResolveRealWorkspaceRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	mem, _ := openTestMemoryStore(t)
	srv := historyServer(t, mem)
	srv.workspace, srv.cfg = real, &Config{}
	return &rewindFixture{srv: srv, project: real, ctx: windowCtx("aaaa1111")}
}

func windowCtx(window string) context.Context {
	return withWindow(withSurface(context.Background(), SurfaceTerminal), window)
}

// exchange stores one question and its answer, as a finished turn does.
func (f *rewindFixture) exchange(t *testing.T, q string) {
	t.Helper()
	sc := f.srv.scope(f.ctx)
	if err := f.srv.memory.AppendTurn(f.ctx, sc, "user", q); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.memory.AppendTurn(f.ctx, sc, "assistant", "answer to "+q); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond) // what happens next is later, as it is in a real chat
}

func (f *rewindFixture) ask(t *testing.T, req protocol.RewindRequest) protocol.HistoryResponse {
	t.Helper()
	var buf bytes.Buffer
	f.srv.handleHistory(f.ctx, json.NewEncoder(&buf), protocol.HistoryRequest{Chats: true, Action: protocol.HistoryRewind,
		HistoryRequestExtras: protocol.HistoryRequestExtras{Rewind: &req}})
	var resp protocol.HistoryResponse
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %q: %v", buf.String(), err)
	}
	return resp
}

func (f *rewindFixture) list(t *testing.T) ([]protocol.RewindQuestion, string) {
	t.Helper()
	resp := f.ask(t, protocol.RewindRequest{List: true})
	if resp.Error != "" || resp.Rewind == nil {
		t.Fatalf("list: %+v", resp)
	}
	return resp.Rewind.Questions, resp.ChatRevision
}

// back rewinds to the drop-th question from the end, as the picker does.
func (f *rewindFixture) back(t *testing.T, drop int, chat, files bool, sessions ...string) protocol.HistoryResponse {
	t.Helper()
	qs, rev := f.list(t)
	if drop > len(qs) {
		t.Fatalf("only %d questions to go back to", len(qs))
	}
	return f.ask(t, protocol.RewindRequest{Drop: drop, Question: qs[drop-1].Text, Revision: rev, Chat: chat, Files: files, Sessions: sessions})
}

func (f *rewindFixture) stored(t *testing.T) []string {
	t.Helper()
	rows, err := f.srv.memory.turnRows(f.ctx, f.srv.scope(f.ctx))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Content)
	}
	return out
}

// edit applies one edit in a review session of its own, as a question's review does.
func (f *rewindFixture) edit(t *testing.T, file, search, replace string) string {
	t.Helper()
	session, err := editapply.NewBackupSessionDir(f.project)
	if err != nil {
		t.Fatal(err)
	}
	applyAnywhere(t, f.project, session, editapply.EditBlock{FilePath: file, Search: search, Replace: replace})
	time.Sleep(2 * time.Millisecond)
	return session
}

func (f *rewindFixture) write(t *testing.T, file, text string) {
	t.Helper()
	p := filepath.Join(f.project, file)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *rewindFixture) read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.project, file))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// The list is the stored questions, newest first, without a fold's summary.
func TestRewindListsTheQuestionsNewestFirst(t *testing.T) {
	f := newRewindFixture(t)
	sc := f.srv.scope(f.ctx)
	_ = f.srv.memory.AppendTurn(f.ctx, sc, "user", continuingPrefix+"the retry work")
	_ = f.srv.memory.AppendTurn(f.ctx, sc, "assistant", foldSummaryLead+"\n\nwe added retries")
	f.exchange(t, "first")
	f.exchange(t, "second")
	qs, rev := f.list(t)
	if len(qs) != 2 || qs[0].Text != "second" || qs[1].Text != "first" || qs[0].At == "" || rev == "" {
		t.Fatalf("questions %+v rev %q, want second then first, the summary left out", qs, rev)
	}
}

// Going back to a question cuts it and everything after it, and only that.
func TestRewindCutsTheChatAtTheQuestion(t *testing.T) {
	f := newRewindFixture(t)
	f.exchange(t, "one")
	f.exchange(t, "two")
	f.exchange(t, "three")
	_, before := f.list(t)
	resp := f.back(t, 2, true, false)
	if resp.Error != "" || resp.Rewind == nil || resp.Rewind.Removed != 4 {
		t.Fatalf("rewind: %+v", resp)
	}
	if got := f.stored(t); len(got) != 2 || got[0] != "one" {
		t.Fatalf("the stored chat is %q, want only the first exchange", got)
	}
	if resp.ChatRevision == "" || resp.ChatRevision == before || len(resp.Turns) != 2 {
		t.Errorf("the answer carries the chat as it now is: rev %q (was %q), %d turns", resp.ChatRevision, before, len(resp.Turns))
	}
	// The store may give the next rows the ids just cut: the revision must
	// still differ from every one a client could hold from before the cut.
	f.exchange(t, "two again")
	f.exchange(t, "three again")
	if now, _ := f.srv.chatRevisionNow(f.ctx, f.srv.scope(f.ctx)); now == before {
		t.Errorf("after the cut and two new exchanges the revision is the old one again: %q", now)
	}
	// Another window's chat is not touched.
	other := windowCtx("bbbb2222")
	_ = f.srv.memory.AppendTurn(other, f.srv.scope(other), "user", "elsewhere")
	f.back(t, 1, true, false)
	if rows, _ := f.srv.memory.turnRows(other, f.srv.scope(other)); len(rows) != 1 {
		t.Errorf("another window's chat lost rows: %d", len(rows))
	}
}

// A chat that moved since the list was made is not cut: a stale revision, or a
// question that is no longer the one at that place.
func TestRewindRefusesAChatThatMoved(t *testing.T) {
	f := newRewindFixture(t)
	f.exchange(t, "one")
	f.exchange(t, "two")
	qs, stale := f.list(t)
	f.exchange(t, "two") // the same question again, landed after the list was drawn
	_, rev := f.list(t)
	for name, req := range map[string]protocol.RewindRequest{
		"stale revision": {Drop: 1, Question: qs[0].Text, Revision: stale, Chat: true},
		"wrong question": {Drop: 1, Question: "one", Revision: rev, Chat: true},
		"nothing to do":  {Drop: 1, Question: "two", Revision: rev},
		"no question":    {Drop: 0, Question: "two", Revision: rev, Chat: true},
		"past the start": {Drop: 9, Question: "two", Revision: rev, Chat: true},
	} {
		if resp := f.ask(t, req); resp.Error == "" {
			t.Errorf("%s: no refusal: %+v", name, resp)
		}
	}
	if got := f.stored(t); len(got) != 6 {
		t.Errorf("a refused rewind changed the chat: %q", got)
	}
}

// A fold's summary is never a point to go back to, and is never cut.
func TestRewindNeverCutsTheSummary(t *testing.T) {
	f := newRewindFixture(t)
	sc := f.srv.scope(f.ctx)
	_ = f.srv.memory.AppendTurn(f.ctx, sc, "user", continuingPrefix+"earlier")
	_ = f.srv.memory.AppendTurn(f.ctx, sc, "assistant", foldSummaryLead+"\n\nsummary")
	f.exchange(t, "after the fold")
	_, rev := f.list(t)
	if resp := f.ask(t, protocol.RewindRequest{Drop: 2, Question: continuingPrefix + "earlier", Revision: rev, Chat: true}); resp.Error == "" {
		t.Fatalf("the summary was taken as a question: %+v", resp)
	}
	f.back(t, 1, true, false)
	if got := f.stored(t); len(got) != 2 || !strings.HasPrefix(got[0], continuingPrefix) {
		t.Errorf("the summary pair must stay: %q", got)
	}
}

// Two questions edited one file: going back before both puts back the first
// version, newest session undone first.
func TestRewindPutsBackEditsNewestFirst(t *testing.T) {
	f := newRewindFixture(t)
	f.write(t, "a.go", "package a // v1\n")
	f.exchange(t, "first")
	s1 := f.edit(t, "a.go", "v1", "v2")
	f.exchange(t, "second")
	s2 := f.edit(t, "a.go", "v2", "v3")
	resp := f.back(t, 2, true, true, s2, s1)
	if resp.Error != "" || resp.Rewind.Restored != 2 || len(resp.Rewind.Kept) != 0 {
		t.Fatalf("rewind: %+v %+v", resp, resp.Rewind)
	}
	if got := f.read(t, "a.go"); got != "package a // v1\n" {
		t.Errorf("a.go is %q, want v1", got)
	}
	if len(f.stored(t)) != 0 {
		t.Error("the chat was not cut")
	}
}

// A file changed by hand since its edit is left as it is and named; the rest
// goes ahead.
func TestRewindLeavesAFileChangedSince(t *testing.T) {
	f := newRewindFixture(t)
	f.write(t, "a.go", "package a // v1\n")
	f.write(t, "b.go", "package b // v1\n")
	f.exchange(t, "first")
	s := f.edit(t, "a.go", "v1", "v2")
	applyAnywhere(t, f.project, s, editapply.EditBlock{FilePath: "b.go", Search: "v1", Replace: "v2"})
	f.write(t, "a.go", "package a // mine\n")
	resp := f.back(t, 1, true, true, s)
	if resp.Error != "" || len(resp.Rewind.Kept) != 1 || resp.Rewind.Kept[0] != "a.go: changed since" {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if f.read(t, "a.go") != "package a // mine\n" {
		t.Error("a file changed since was overwritten")
	}
	if f.read(t, "b.go") != "package b // v1\n" {
		t.Errorf("b.go was not put back: %q", f.read(t, "b.go"))
	}
}

// A file an edit made is removed.
func TestRewindRemovesAFileTheEditMade(t *testing.T) {
	f := newRewindFixture(t)
	f.exchange(t, "make it")
	s := f.edit(t, "new.go", "", "package n\n")
	if resp := f.back(t, 1, false, true, s); resp.Error != "" || resp.Rewind.Restored != 1 {
		t.Fatalf("rewind: %+v %+v", resp, resp.Rewind)
	}
	if _, err := os.Stat(filepath.Join(f.project, "new.go")); !os.IsNotExist(err) {
		t.Errorf("new.go is still there (%v)", err)
	}
	if len(f.stored(t)) != 2 {
		t.Error("files only: the chat must stay")
	}
}

// A folder that is not one of the project's backup sessions is never undone.
func TestRewindTakesOnlyTheProjectsBackups(t *testing.T) {
	f := newRewindFixture(t)
	f.write(t, "a.go", "package a // v1\n")
	f.exchange(t, "first")
	real := f.edit(t, "a.go", "v1", "v2")
	elsewhere := t.TempDir()
	_ = os.CopyFS(elsewhere, os.DirFS(real))
	resp := f.back(t, 1, false, true, elsewhere, filepath.Join(f.project, ".mochiii", "backups", ".."))
	if resp.Error != "" || resp.Rewind.Restored != 0 || len(resp.Rewind.Kept) != 2 {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if f.read(t, "a.go") != "package a // v2\n" {
		t.Error("a session from outside the project's backups was undone")
	}
}

// Deletes this chat's agent made since the question before come back; another
// window's, and older ones, stay in the trash.
func TestRewindBringsBackThisChatsDeletes(t *testing.T) {
	f := newRewindFixture(t)
	for _, name := range []string{"old.txt", "mine.txt", "theirs.txt"} {
		f.write(t, name, name)
	}
	del := func(ctx context.Context, path string) {
		raw, _ := json.Marshal(map[string]string{"path": path})
		if res, err := f.srv.builtinDelete(ctx, raw, nil); err != nil || res.IsError {
			t.Fatalf("delete %s: %+v %v", path, res, err)
		}
	}
	del(f.ctx, "old.txt")
	f.exchange(t, "first")
	del(f.ctx, "mine.txt")
	del(windowCtx("bbbb2222"), "theirs.txt")
	f.exchange(t, "second")
	resp := f.back(t, 1, true, true)
	if resp.Error != "" || len(resp.Rewind.Undeleted) != 1 || resp.Rewind.Undeleted[0] != "mine.txt" {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if f.read(t, "mine.txt") != "mine.txt" {
		t.Error("this chat's delete was not put back")
	}
	for _, name := range []string{"old.txt", "theirs.txt"} {
		if _, err := os.Stat(filepath.Join(f.project, name)); !os.IsNotExist(err) {
			t.Errorf("%s came back; it was not this question's", name)
		}
	}
}

// A move goes back while both ends are as it left them, and not otherwise.
func TestRewindMovesBackOnlyWhileUnchanged(t *testing.T) {
	f := newRewindFixture(t)
	f.write(t, "a.txt", "a")
	f.write(t, "c.txt", "c")
	f.exchange(t, "first")
	move := func(from, to string) {
		raw, _ := json.Marshal(map[string]string{"from": from, "to": to})
		if res, err := f.srv.builtinMove(f.ctx, raw, nil); err != nil || res.IsError {
			t.Fatalf("move: %+v %v", res, err)
		}
	}
	move("a.txt", "b/a.txt")
	move("c.txt", "d.txt")
	f.exchange(t, "second")
	f.write(t, "d.txt", "changed")
	resp := f.back(t, 1, true, true)
	if resp.Error != "" || len(resp.Rewind.Unmoved) != 1 || len(resp.Rewind.Kept) != 1 || resp.Rewind.Kept[0] != "d.txt: changed since" {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if f.read(t, "a.txt") != "a" {
		t.Error("the unchanged move was not taken back")
	}
	if f.read(t, "d.txt") != "changed" {
		t.Error("a moved file changed since was moved back")
	}
}

// A move record is a file on disk naming where to write: both ends are judged
// again, as a move's are, and one that leads outside where a move may write is
// left alone.
func TestRewindJudgesAMoveRecordAgain(t *testing.T) {
	f := newRewindFixture(t)
	home, _ := editapply.RealHomeDir()
	f.write(t, "key.txt", "moved here")
	f.exchange(t, "first")
	time.Sleep(2 * time.Millisecond)
	rec := moveRecord{ID: "20261211-000000-0000abcd", From: filepath.Join(home, ".ssh", "id_ed25519"), To: filepath.Join(f.project, "key.txt"),
		FromDisplay: "~/.ssh/id_ed25519", ToDisplay: "key.txt", At: time.Now().UTC(), Surface: string(SurfaceTerminal), Window: "aaaa1111"}
	if info, err := os.Lstat(rec.To); err == nil {
		rec.Size, rec.ModTime = info.Size(), info.ModTime().UTC()
	}
	dir := filepath.Join(f.project, ".mochiii", movesDirName)
	_ = os.MkdirAll(dir, 0o700)
	data, _ := json.Marshal(rec)
	_ = os.WriteFile(filepath.Join(dir, rec.ID+".json"), data, 0o600)
	f.exchange(t, "second")
	resp := f.back(t, 1, false, true)
	if resp.Error != "" || len(resp.Rewind.Unmoved) != 0 || len(resp.Rewind.Kept) != 1 {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if _, err := os.Stat(rec.From); !os.IsNotExist(err) {
		t.Errorf("a forged record wrote into ~/.ssh (%v)", err)
	}
}

// When putting a file back fails, the chat is left as it was.
func TestRewindStopsBeforeCuttingWhenAFileFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder's write bit does not stop a write on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only folder")
	}
	f := newRewindFixture(t)
	f.write(t, "locked/a.go", "package a // v1\n")
	f.exchange(t, "first")
	s := f.edit(t, "locked/a.go", "v1", "v2")
	dir := filepath.Join(f.project, "locked")
	_ = os.Chmod(dir, 0o555)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	resp := f.back(t, 1, true, true, s)
	if resp.Error != "" || resp.Rewind == nil || resp.Rewind.Stopped == "" {
		t.Fatalf("rewind: %+v", resp)
	}
	if len(f.stored(t)) != 2 {
		t.Error("the chat was cut though its files were not put back")
	}
}

// A rewind of the conversation only leaves the files.
func TestRewindChatOnlyLeavesTheFiles(t *testing.T) {
	f := newRewindFixture(t)
	f.write(t, "a.go", "package a // v1\n")
	f.exchange(t, "first")
	s := f.edit(t, "a.go", "v1", "v2")
	if resp := f.back(t, 1, true, false, s); resp.Error != "" || resp.Rewind.Restored != 0 {
		t.Fatalf("rewind: %+v", resp.Rewind)
	}
	if f.read(t, "a.go") != "package a // v2\n" || len(f.stored(t)) != 0 {
		t.Error("conversation only: the chat goes, the files stay")
	}
}

// The daemon says it can.
func TestTheDaemonOffersRewind(t *testing.T) {
	f := newRewindFixture(t)
	if !containsString(f.srv.features(), protocol.FeatureRewind) {
		t.Errorf("features %v lack %q", f.srv.features(), protocol.FeatureRewind)
	}
}
