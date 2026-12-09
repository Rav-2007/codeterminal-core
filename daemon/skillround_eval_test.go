//go:build eval

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/editapply"
)

// ROUND 8's FIXTURES PROVE THEIR OWN PREMISES, with no model and no key.

// A TASK'S PRIVATE FACTS ARE IN ITS SKILL AND NOWHERE THE AGENT CAN SEE
// WITHOUT IT: not in its project, not in its prompt. A fact that leaked would
// let the arm without skills pass by reading it.
func TestPrivateFactsStayPrivate(t *testing.T) {
	for _, spec := range skillTaskSpecs {
		data, err := os.ReadFile(filepath.Join(taskFixtureRoot, spec.name, "private.txt"))
		if os.IsNotExist(err) {
			continue // fixtures_v2 measures effort, not knowledge: its format is documented
		}
		if err != nil {
			t.Fatal(err)
		}
		visible := readAll(t, filepath.Join(taskFixtureRoot, spec.name, "workspace")) +
			readAll(t, filepath.Join(taskFixtureRoot, spec.name, "task.txt"))
		skill := readAll(t, filepath.Join(taskFixtureRoot, spec.name, "skills"))
		for _, fact := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if strings.Contains(strings.ToLower(visible), strings.ToLower(fact)) {
				t.Errorf("%s: the private fact %q is visible without the skill", spec.name, fact)
			}
			if !strings.Contains(strings.ToLower(skill), strings.ToLower(fact)) {
				t.Errorf("%s: the private fact %q is not in its skill", spec.name, fact)
			}
		}
	}
}

// readAll is every file under path (or the file), concatenated.
func readAll(t *testing.T, path string) string {
	t.Helper()
	var b strings.Builder
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(p)
			b.Write(data)
			b.WriteByte('\n')
		}
		return nil
	})
	return b.String()
}

// roundScriptsCanRun is TestTaskSuccess's pre-flight for a round whose skills
// carry scripts: whether a turn here could run one, asked as a turn asks it,
// of a server WITH a workspace. Without one no sandbox is ever chosen
// (mcp.ResolveMode), so every such round would be void on every host: a
// stand-in dry run caught exactly that before Round 8's first trial.
func roundScriptsCanRun(mcpCfg MCPConfig, workspace string) bool {
	return (&Server{cfg: &Config{MCP: mcpCfg}, workspace: workspace}).skillScriptConfined()
}

// THE PRE-FLIGHT ASKS AS A TURN DOES: where a turn's server can run a skill's
// script, the round's pre-flight does not call the round void.
func TestTheRoundPreflightAsksAsATurnDoes(t *testing.T) {
	turn := &Server{cfg: &Config{}, workspace: t.TempDir()}
	if !turn.skillScriptConfined() {
		t.Skip("this host cannot run a skill's script, so the pre-flight voids a round here, as it should")
	}
	if !roundScriptsCanRun(MCPConfig{}, t.TempDir()) {
		t.Fatal("a turn here can run a skill's script, but the pre-flight would call the round void")
	}
}

// A SCRIPT SKILL IS ENOUGH: its script, run by the real run_skill_script in a
// turn's working copy, makes what the task asks for -- after the task's own
// edits that come before it (skill_call.json's apply_first, from the solution)
// -- and the hidden tests pass on what it offers. Where this host cannot run a
// skill's script, the round is void anyway (TestTaskSuccess's pre-flight).
func TestSkillTaskSkillsSuffice(t *testing.T) {
	for _, spec := range skillTaskSpecs {
		raw, err := os.ReadFile(filepath.Join(taskFixtureRoot, spec.name, "skill_call.json"))
		if os.IsNotExist(err) {
			continue // a knowledge task: its skill is text, checked by TestPrivateFactsStayPrivate
		}
		t.Run(spec.name, func(t *testing.T) {
			var call struct {
				Skill, Script string
				Args          []string
				ApplyFirst    []string `json:"apply_first"`
				ExpectOutput  string   `json:"expect_output"`
			}
			if err := json.Unmarshal(raw, &call); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			home := t.TempDir()
			old := skillsHome
			skillsHome = func() (string, error) { return home, nil }
			t.Cleanup(func() { skillsHome = old })
			installRoundSkills(t, filepath.Join(home, ".mochiii", personalSkillsDir))

			dir := freshTaskWorkspace(t, spec.name)
			s := &Server{cfg: &Config{}, workspace: dir, logger: quietLogger()}
			if !s.skillScriptConfined() {
				t.Skip("this host cannot run a skill's script")
			}
			var first []editapply.EditBlock
			for _, rel := range call.ApplyFirst {
				after, _ := os.ReadFile(filepath.Join(taskFixtureRoot, spec.name, "solution", rel))
				before, _ := os.ReadFile(filepath.Join(dir, rel))
				first = append(first, editapply.EditBlock{FilePath: rel, Search: string(before), Replace: string(after)})
			}
			if refused := applyProposals(dir, first); refused != 0 {
				t.Fatalf("%d of the edits before the script were refused", refused)
			}
			sink := &proposalSink{stageFrom: s.workingCopySource("auto")}
			t.Cleanup(sink.discard)
			args, _ := json.Marshal(map[string]any{"skill": call.Skill, "script": call.Script, "args": call.Args})
			res, err := s.builtinRunSkillScript(context.Background(), args, sink)
			if err != nil || res.IsError || !strings.Contains(res.Content, call.ExpectOutput) {
				t.Fatalf("the script: %v\n%s", err, res.Content)
			}
			blocks, _, _ := sink.finish()
			if refused := applyProposals(dir, blocks); refused != 0 {
				t.Fatalf("%d of the script's offered edits were refused", refused)
			}
			if why := gradeTask(spec, dir); why != "" {
				t.Errorf("with its skill's script the task still fails: %s", why)
			}
		})
	}
}
