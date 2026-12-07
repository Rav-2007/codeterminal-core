package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/protocol"
)

// /skills (skills.go).

const reviewSkill = "---\nname: review\ndescription: Review a change.\nallowed-tools: read_file, grep\n---\nRead it all, then list the risks.\n"

// skillsModel is a chat in root whose daemon reads skills, with the project's
// answer as given.
func skillsModel(root string, st *protocol.InstructionsState) chatModel {
	m := newTestModelWithRoot(root)
	m.instr = instructionsUI{supported: true, skills: true, state: st}
	return m
}

// RUNNING A SKILL SENDS THE REQUEST WITH THE SKILL NAMED, which is what lets the
// daemon narrow the turn; the chat shows what was typed.
//
// Neuter check: drop `skill: word` from skillsCommand's taskFields.
func TestRunningASkillNamesItInTheRequest(t *testing.T) {
	root := realTempDir(t)
	m, req := typedRequest(t, skillsModel(root, &protocol.InstructionsState{Decided: true, Trusted: true}), "/skills review the last commit")
	if req.Skill != "review" || req.Prompt != "the last commit" {
		t.Errorf("sent skill %q prompt %q", req.Skill, req.Prompt)
	}
	if got := userTurns(m); len(got) != 1 || got[0] != "/skills review the last commit" {
		t.Errorf("the chat shows %v", got)
	}
}

// A PROJECT WITH ONLY SKILLS IS ASKED ABOUT, by name; v shows them before the
// yes; the yes says what it kept. A project without skills keeps today's words.
//
// Neuter check: drop `|| m.projectSkillCount() > 0` from instructionsToAsk.
func TestTheQuestionCoversAProjectsSkills(t *testing.T) {
	root := realTempDir(t)
	writeTempFile(t, filepath.Join(root, filepath.FromSlash(protocol.ProjectSkillsDir), "review"), "SKILL.md", reviewSkill)
	daemon := instructionsDaemon(t, protocol.InstructionsState{File: protocol.InstructionsFile, Skills: 1}, "")
	m := skillsModel(root, &protocol.InstructionsState{File: protocol.InstructionsFile, Skills: 1})
	m = typeText(m, "what now?")
	m, _ = pressEnter(m)
	if m.instr.asked == nil {
		t.Fatal("a project with only a skill was not asked about")
	}
	if last := lastTurn(t, m); !strings.Contains(last, "a skill in .mochiii/skills") || !strings.Contains(last, "It came with the repository") {
		t.Errorf("the question does not name the skill:\n%s", last)
	}
	if screen := plainScreen(m); !strings.Contains(screen, "Use this project's skills? y yes · v view · n no") {
		t.Errorf("the question line:\n%s", screen)
	}
	next, _ := settled(m).Update(runeKey("v"))
	m = next.(chatModel)
	if last := lastTurn(t, m); !strings.Contains(last, "review  from .mochiii/skills/review/SKILL.md") ||
		!strings.Contains(last, "list the risks") || len(daemon.requests()) != 0 {
		t.Errorf("v did not show the skill here:\n%s", last)
	}
	m, _ = answerIt(t, m, "y")
	if said := m.turns[len(m.turns)-2].text; !strings.Contains(said, "Using this project's skills from now on") {
		t.Errorf("the yes was confirmed as %q", said)
	}
	plain := skillsModel(root, &protocol.InstructionsState{File: protocol.InstructionsFile, Exists: true, Bytes: 10, Lines: 1})
	if _, about := plain.askedAbout(); about != protocol.InstructionsFile {
		t.Errorf("a project with no skill is asked about %q", about)
	}
}

// A CHANGE IN THE PROJECT'S SKILLS IS SAID ONCE, and recorded as seen.
func TestAChangeInTheSkillsIsSaid(t *testing.T) {
	line := changedSkillsLine([]string{"+deploy", "~review", "-old"})
	for _, want := range []string{"deploy added", "review changed", "old removed", "/skills"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q lacks %q", line, want)
		}
	}
}

// /skills LISTS WHAT THE DAEMON READ: in use or not, what it narrows to, what
// was ignored, and the folders that are not skills.
func TestSkillsListsWhatTheDaemonRead(t *testing.T) {
	text := skillsListing([]protocol.SkillInfo{
		{Name: "review", Source: "project", Description: "Review a change.", AllowedTools: []string{"read_file"}, Notes: []string{"model is not used here"}},
		{Name: "notes", Source: "yours", Description: "Release notes.", InUse: true},
		{Name: "Bad", Source: "project", Problem: "not a skill name"},
	}, &protocol.InstructionsState{Skills: 1})
	for _, want := range []string{"review", "(not in use yet)", "only read_file", "⚠ model is not used here", "notes",
		"Bad: not a skill name", "once you say yes"} {
		if !strings.Contains(text, want) {
			t.Errorf("the listing lacks %q:\n%s", want, text)
		}
	}
}

// /skills new WRITES A TEMPLATE; /skills import COPIES CLAUDE CODE'S, never over
// one that is there, never a link, never a folder with no SKILL.md.
//
// Neuter check: drop the "is already there" check in importClaudeSkills.
func TestSkillsNewAndImport(t *testing.T) {
	root := realTempDir(t)
	m := skillsModel(root, nil)
	if said := m.newSkill("release-notes"); !strings.Contains(said, "Wrote .mochiii/skills/release-notes/SKILL.md") {
		t.Fatalf("new said %q", said)
	}
	if got := readFileString(t, filepath.Join(root, ".mochiii", "skills", "release-notes", "SKILL.md")); !strings.Contains(got, "name: release-notes") {
		t.Errorf("the template is %q", got)
	}
	claude := filepath.Join(root, ".claude", "skills")
	writeTempFile(t, filepath.Join(claude, "review"), "SKILL.md", reviewSkill)
	writeTempFile(t, filepath.Join(claude, "review", "ref"), "style.md", "Short.")
	writeTempFile(t, filepath.Join(claude, "release-notes"), "SKILL.md", "theirs")
	writeTempFile(t, filepath.Join(claude, "empty"), "notes.md", "no skill here")
	if err := os.Symlink("/etc/hostname", filepath.Join(claude, "review", "link.md")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	said := m.importClaudeSkills("")
	if !strings.Contains(said, "review (2 file(s))") || !strings.Contains(said, "release-notes: .mochiii/skills/release-notes is already there") {
		t.Errorf("import said:\n%s", said)
	}
	if got := readFileString(t, filepath.Join(root, ".mochiii", "skills", "release-notes", "SKILL.md")); strings.Contains(got, "theirs") {
		t.Error("import overwrote a skill")
	}
	if _, err := os.Lstat(filepath.Join(root, ".mochiii", "skills", "review", "link.md")); err == nil {
		t.Error("a link was copied")
	}
	if got := readFileString(t, filepath.Join(root, ".mochiii", "skills", "review", "ref", "style.md")); got != "Short." {
		t.Errorf("ref/style.md is %q", got)
	}
}

// A HEADLESS RUN TAKES --skill, never with --task, and sends it.
func TestAHeadlessRunTakesASkill(t *testing.T) {
	if _, err := parseHeadlessFlags(headlessFlags{skill: "review", task: "fix"}); err == nil {
		t.Error("--skill with --task was accepted")
	}
	if _, err := parseHeadlessFlags(headlessFlags{skill: "../x"}); err == nil {
		t.Error("--skill took a path")
	}
	o, err := parseHeadlessFlags(headlessFlags{skill: "review", output: "json"})
	if err != nil {
		t.Fatal(err)
	}
	_, req := headlessDaemon(t, []string{protocol.FeatureUnattended, protocol.FeatureSkills}, aRunThatAsksToBuildThenProposesAnEdit(make(chan protocol.ToolApprovalResponse, 1)))
	runInto(t, realTempDir(t), o)
	if p := <-req; p.Skill != "review" {
		t.Errorf("the request names skill %q", p.Skill)
	}
}
