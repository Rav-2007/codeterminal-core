package tui

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// YOUR OWN COMMANDS, READ THE SAME WAY BY BOTH CLIENTS (roadmap C2b). The VS
// Code client reads .mochiii/commands and ~/.mochiii/commands itself
// (clients/vscode/src/userCommands.ts); a file that is a command in one client
// and skipped in the other, or a limit that differs, would make the same
// project behave differently in the two. Its behaviour has its own tests there;
// this holds the rules it shares with usercommands.go.

const (
	vscodeUserCommands    = "../vscode/src/userCommands.ts"
	vscodeCommandsCommand = "../vscode/src/commandsCommand.ts"
)

func TestUserCommandRulesAgreeAcrossClients(t *testing.T) {
	raw, err := os.ReadFile(vscodeUserCommands)
	if err != nil {
		t.Fatalf("reading the VS Code userCommands.ts: %v", err)
	}
	src := strings.ReplaceAll(string(raw), "\r\n", "\n") // a Windows checkout's line endings

	pattern := regexp.MustCompile(`const NAME_PATTERN = /(.+)/;`).FindStringSubmatch(src)
	if pattern == nil {
		t.Fatal("NAME_PATTERN not found in userCommands.ts")
	}
	if pattern[1] != userCommandNamePattern.String() {
		t.Errorf("a command name is %s in VS Code and %s here", pattern[1], userCommandNamePattern.String())
	}

	for name, want := range map[string]int{
		"MAX_USER_COMMANDS_PER_SOURCE": maxUserCommandsPerSource,
		"MAX_USER_COMMAND_BYTES":       maxUserCommandBytes,
		"MAX_USER_COMMAND_NAME_LEN":    maxUserCommandNameLen,
		"SHOWN_COMMAND_LINES":          shownCommandLines,
	} {
		m := regexp.MustCompile(`export const ` + name + ` = ([0-9]+)(?: << ([0-9]+))?;`).FindStringSubmatch(src)
		if m == nil {
			t.Errorf("%s not found in userCommands.ts", name)
			continue
		}
		got, _ := strconv.Atoi(m[1])
		if m[2] != "" {
			shift, _ := strconv.Atoi(m[2])
			got <<= shift
		}
		if got != want {
			t.Errorf("%s is %d in VS Code and %d here", name, got, want)
		}
	}

	for _, s := range []string{
		`'` + userSourceProject + `'`,
		`'` + userSourcePersonal + `'`,
		`'` + claudeCommandsDir + `'`,
		`PERSONAL_COMMANDS_DIR = '` + personalCommandsDir + `'`,
	} {
		if !strings.Contains(src, s) {
			t.Errorf("userCommands.ts does not have %s, as usercommands.go does", s)
		}
	}
}

func TestCommandTemplateAgreesAcrossClients(t *testing.T) {
	raw, err := os.ReadFile(vscodeCommandsCommand)
	if err != nil {
		t.Fatalf("reading the VS Code commandsCommand.ts: %v", err)
	}
	// A Windows checkout gives the file CRLF line endings; the template is what
	// the code holds, with \n (CI, 2026-12-12).
	src := strings.ReplaceAll(string(raw), "\r\n", "\n")
	m := regexp.MustCompile("(?s)export const COMMAND_TEMPLATE = `(.*?)`;").FindStringSubmatch(src)
	if m == nil {
		t.Fatal("COMMAND_TEMPLATE not found in commandsCommand.ts")
	}
	if m[1] != commandTemplate {
		t.Errorf("/commands new writes\n%q in VS Code and\n%q here", m[1], commandTemplate)
	}
}
