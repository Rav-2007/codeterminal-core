package tui

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// SKILLS, WRITTEN AND COPIED THE SAME WAY BY BOTH CLIENTS (roadmap C2c). The
// daemon reads skills for every client; what each client does itself is write
// the files /skills new, import and add make. A skill name one client writes
// and the other refuses, or a different template or bound, would make the two
// disagree about the same folder. clients/vscode/src/skillsCommands.ts has
// its own tests; this holds the rules it shares with skills.go.

const vscodeSkillsCommands = "../vscode/src/skillsCommands.ts"

func TestSkillRulesAgreeAcrossClients(t *testing.T) {
	raw, err := os.ReadFile(vscodeSkillsCommands)
	if err != nil {
		t.Fatalf("reading the VS Code skillsCommands.ts: %v", err)
	}
	src := strings.ReplaceAll(string(raw), "\r\n", "\n") // a Windows checkout's line endings

	pattern := regexp.MustCompile(`export const SKILL_NAME_PATTERN = /(.+)/;`).FindStringSubmatch(src)
	if pattern == nil {
		t.Fatal("SKILL_NAME_PATTERN not found in skillsCommands.ts")
	}
	if pattern[1] != skillNamePattern.String() {
		t.Errorf("a skill name is %s in VS Code and %s here", pattern[1], skillNamePattern.String())
	}

	for name, want := range map[string]int{
		"MAX_SKILL_IMPORT_FILES":   maxSkillImportFiles,
		"MAX_SKILL_IMPORT_BYTES":   maxSkillImportBytes,
		"MAX_SKILLS_IMPORTED":      maxSkillsImported,
		"MAX_SKILL_FOLDERS_WALKED": maxSkillFoldersWalked,
	} {
		m := regexp.MustCompile(`export const ` + name + ` = ([0-9]+)(?: << ([0-9]+))?;`).FindStringSubmatch(src)
		if m == nil {
			t.Errorf("%s not found in skillsCommands.ts", name)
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
		`CLAUDE_SKILLS_DIR = '` + claudeSkillsDir + `'`,
		`PERSONAL_SKILLS_REL = '` + personalSkillsRel + `'`,
		`SKILL_FILE = '` + skillFileNameForClient + `'`,
	} {
		if !strings.Contains(src, s) {
			t.Errorf("skillsCommands.ts does not have %s, as skills.go does", s)
		}
	}

	m := regexp.MustCompile("(?s)export const SKILL_TEMPLATE = `(.*?)`;").FindStringSubmatch(src)
	if m == nil {
		t.Fatal("SKILL_TEMPLATE not found in skillsCommands.ts")
	}
	if m[1] != skillTemplate {
		t.Errorf("/skills new writes\n%q in VS Code and\n%q here", m[1], skillTemplate)
	}
}
