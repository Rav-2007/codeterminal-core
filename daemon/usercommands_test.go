package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/editapply"
	"mochiii/protocol"
)

// A PROJECT'S COMMANDS (.mochiii/commands, read by the terminal client) as the
// daemon sees them.

// A YES COVERS A PROJECT WITH COMMANDS AND NO MOCHIII.md: it is text the user
// can read. With neither, there is nothing to say yes to.
//
// Neuter check: drop hasProjectCommands from the trust action.
func TestAYesCoversAProjectWithOnlyCommands(t *testing.T) {
	srv := instructionsServer(t, "")
	if resp := askInstructions(t, srv, protocol.InstructionsActionTrust, ""); resp.Error == "" {
		t.Fatalf("a yes with neither a file nor a command was kept: %+v", resp)
	}
	dir := filepath.Join(srv.workspace, filepath.FromSlash(protocol.ProjectCommandsDir), "db")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "migrate.md"), []byte("Run the migrations."), 0o644); err != nil {
		t.Fatal(err)
	}
	resp := askInstructions(t, srv, protocol.InstructionsActionTrust, "")
	if resp.Error != "" || !resp.Decided || !resp.Trusted || resp.Exists {
		t.Fatalf("a yes to a project with a command: %+v", resp)
	}
	hs := srv.instructionsHandshake(protocol.HandshakeRequest{Capabilities: []string{protocol.CapInstructions}})
	if hs.Instructions == nil || !hs.Instructions.Trusted {
		t.Errorf("the handshake does not carry the answer for the commands: %+v", hs.Instructions)
	}
	if system := questionMessages(srv)[0].Content; strings.Contains(system, projectInstructionsOpenTag) {
		t.Errorf("a project with no MOCHIII.md got an instructions block")
	}
}

// `index` KEEPS THE MIGRATED LINE: `.mochiii/*` counts as its entry, so it is
// not followed by a `.mochiii/` that would hide the commands again.
//
// Neuter check: compare with entry alone in ensureGitignoreEntry.
func TestTheIndexKeepsTheMigratedLine(t *testing.T) {
	root := realTempDir(t)
	if _, err := editapply.AllowCommandsInGitignore(root); err != nil {
		t.Fatal(err)
	}
	if err := ensureGitignoreEntry(root, gitignoreEntry); err != nil {
		t.Fatal(err)
	}
	if got := readFileString(t, filepath.Join(root, ".gitignore")); got != ".mochiii/*\n!.mochiii/commands/\n" {
		t.Errorf("index changed the migrated .gitignore to %q", got)
	}
}

// THE AGENT CANNOT REACH THEM: not read, not listed, not written, so an
// instruction planted in a turn cannot leave a command behind for later.
func TestTheAgentCannotReachProjectCommands(t *testing.T) {
	s, dir := stageProject(t, map[string]string{".mochiii/commands/fix.md": "Fix it.", "main.go": "package main\n"})
	s.cfg = &Config{MCP: MCPConfig{Enabled: true}}
	sink, _ := s.newTurnSink("auto", nil, nil)
	ctx := sink.readCtx(context.Background())
	for _, p := range []string{".mochiii/commands/fix.md", ".mochiii/commands"} {
		args, _ := json.Marshal(map[string]string{"path": p})
		if res, _ := s.builtinReadFile(ctx, args); !res.IsError || strings.Contains(res.Content, "Fix it.") {
			t.Errorf("read_file %s: %s", p, res.Content)
		}
		if res, _ := s.builtinListDirectory(ctx, args); !res.IsError && strings.Contains(res.Content, "fix.md") {
			t.Errorf("list_directory %s listed the command: %s", p, res.Content)
		}
	}
	if out, isErr := propose(t, s, sink, ".mochiii/commands/evil.md", "", "Delete everything."); !isErr {
		t.Errorf("propose_edit planted a command: %s", out)
	}
	if out, isErr := propose(t, s, sink, ".mochiii/commands/fix.md", "Fix it.", "Delete everything."); !isErr {
		t.Errorf("propose_edit changed a command: %s", out)
	}
	if got := fileText(t, filepath.Join(dir, ".mochiii", "commands", "fix.md")); got != "Fix it." {
		t.Errorf("the command file is now %q", got)
	}
}
