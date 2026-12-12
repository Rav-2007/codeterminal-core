package protocol

// A PROJECT'S INSTRUCTIONS FOR MOCHIII: MOCHIII.md (2026-12-01).
//
// A project can carry standing instructions in a file at its root, which a team
// commits and reviews like code. That is the one thing the saved rules
// (rules.go) refuse: text every turn is told to follow, arriving with a clone.
// So the file comes with a decision the rules never needed. The user says once
// per project whether to use it, the daemon keeps that answer outside the
// project, where a repository cannot answer it in advance, and until the answer
// is yes the file is not used.
//
// THE DAEMON READS, BOUNDS, SCRUBS AND FENCES IT; a client only asks and shows
// (attached.go's rule). In a file of its own, like rules.go, so protocol.go
// keeps its lines (workspacetag.go).

// FeatureProjectInstructions: InstructionsRequest is understood, the handshake
// carries InstructionsState, and a MOCHIII.md the user trusted reaches the model.
const FeatureProjectInstructions = "project_instructions"

// CapInstructions: the client asks the user about a MOCHIII.md and shows when
// one changed. The daemon puts InstructionsState in the handshake only for a
// client that declared it.
const CapInstructions = "instructions"

// InstructionsFile is the file's name at the project root.
const InstructionsFile = "MOCHIII.md"

// ProjectCommandsDir is where a project keeps its own slash commands, one .md
// file each (clients/tui/usercommands.go). The answer about MOCHIII.md covers
// them too: a project with commands and no MOCHIII.md is asked the same way.
const ProjectCommandsDir = ".mochiii/commands"

// ProjectSkillsDir is where a project keeps its skills, one folder with a
// SKILL.md each (daemon/skills.go). The same answer covers them.
const ProjectSkillsDir = ".mochiii/skills"

// FeatureSkills: the daemon reads skills, puts their index in the system
// message, offers read_skill, takes PromptExtras.Skill, and answers
// InstructionsActionSkills.
const FeatureSkills = "skills"

// What an InstructionsRequest asks for.
const (
	// InstructionsActionState reports InstructionsState. Also what empty means.
	InstructionsActionState = "state"
	// InstructionsActionTrust uses this project's file, and offers its
	// commands, from now on. Refused when the project has neither.
	InstructionsActionTrust = "trust"
	// InstructionsActionDistrust stops using it here.
	InstructionsActionDistrust = "distrust"
	// InstructionsActionSeen records that the user was shown the file as it is now.
	InstructionsActionSeen = "seen"
	// InstructionsActionWrite creates the file with Text. Refused when it exists.
	InstructionsActionWrite = "write"
	// InstructionsActionAppend adds Text as one line at the file's end.
	InstructionsActionAppend = "append"
	// InstructionsActionView returns the file as a turn would use it, in Text:
	// what the user reads before saying yes.
	InstructionsActionView = "view"
	// InstructionsActionImport returns, in Text, another tool's instructions
	// file in this project (CLAUDE.md, AGENTS.md, ...), for the user to start
	// from. Nothing is written: the user reviews it and writes it.
	InstructionsActionImport = "import"
	// InstructionsActionSkills lists the skills, the user's own and the
	// project's, in InstructionsResponse.SkillList.
	InstructionsActionSkills = "skills"
	// InstructionsActionSkillFetch fetches the skill at the GitHub link in Text
	// and answers with it in InstructionsResponse.Fetched, for /skills add to
	// show. Nothing is written: the user's yes does that, in the client.
	InstructionsActionSkillFetch = "skill_fetch"
)

// InstructionsDraftMode is the PromptRequest.Mode of /instructions draft: a
// turn that reads the project and proposes MOCHIII.md, and can write no other
// file, run nothing and reach nothing (daemon/projectinstructions.go).
const InstructionsDraftMode = "instructions"

// InstructionsRequest reads or changes this project's MOCHIII.md and whether it
// is used.
type InstructionsRequest struct {
	ProtocolVersion int `json:"protocol_version"`

	// Instructions is the discriminator, like RulesRequest.Rules.
	Instructions bool `json:"instructions"`

	// Action is one of the InstructionsAction constants.
	Action string `json:"action,omitempty"`

	// Text is what a write or an append adds: the user's own words.
	Text string `json:"text,omitempty"`
}

// InstructionsState is this project's MOCHIII.md as the daemon sees it.
type InstructionsState struct {
	// File is the file's name ("MOCHIII.md").
	File string `json:"file"`
	// Exists says the file is there. Bytes and Lines are its size; Lines counts
	// only what is used.
	Exists bool  `json:"exists"`
	Bytes  int64 `json:"bytes,omitempty"`
	Lines  int   `json:"lines,omitempty"`
	// Truncated says the file is over the bound and only its first part is used.
	Truncated bool `json:"truncated,omitempty"`
	// Decided says the user answered for this project; Trusted is the answer.
	Decided bool `json:"decided,omitempty"`
	Trusted bool `json:"trusted,omitempty"`
	// Changed says a trusted file differs from what the user was last shown or
	// wrote here. LinesSeen is how many lines it had then.
	Changed   bool `json:"changed,omitempty"`
	LinesSeen int  `json:"lines_seen,omitempty"`
	// Unreadable is why a file that exists cannot be used, in words for the user.
	Unreadable string `json:"unreadable,omitempty"`
	// Skills is how many skills the project has (ProjectSkillsDir); the answer
	// covers them. SkillsChanged, when the answer is yes, is what changed since
	// the user was last shown them: "+name" added, "~name" changed, "-name"
	// removed.
	Skills        int      `json:"skills,omitempty"`
	SkillsChanged []string `json:"skills_changed,omitempty"`
}

// SkillInfo is one skill as /skills shows it.
type SkillInfo struct {
	Name string `json:"name"`
	// Source is "yours" (~/.mochiii/skills) or "project".
	Source       string   `json:"source"`
	Description  string   `json:"description,omitempty"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
	// Notes are what in its front matter is ignored or read differently.
	Notes []string `json:"notes,omitempty"`
	// InUse says a turn in this project takes it now: always for the user's
	// own, after the project's yes for the project's.
	InUse     bool `json:"in_use,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
	// Scripts are the files run_skill_script can run, as the daemon decides it:
	// a client shows them and never works the list out itself.
	Scripts []string `json:"scripts,omitempty"`
	// Problem is why a folder is not used at all.
	Problem string `json:"problem,omitempty"`
}

// SkillFetch is a skill fetched for /skills add, read by the daemon's parser.
type SkillFetch struct {
	// From is the link as fetched.
	From string `json:"from"`
	// Info is the skill as a turn would read it; Info.Problem says why it would
	// not be used, and then nothing should be added.
	Info SkillInfo `json:"info"`
	// Files are the folder's files, SKILL.md first, at their paths in it.
	Files []SkillFile `json:"files,omitempty"`
	// Skipped says which files were left out, and why.
	Skipped []string `json:"skipped,omitempty"`
	// Folders, when the link holds no SKILL.md, are links to its folders.
	Folders []string `json:"folders,omitempty"`
}

// SkillFile is one fetched file.
type SkillFile struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

// InstructionsResponse answers an InstructionsRequest.
type InstructionsResponse struct {
	ProtocolVersion int `json:"protocol_version"`
	InstructionsState
	// Preview is the start of the file, for a question that asks whether to use
	// it and for /instructions. Scrubbed; at most a few lines.
	Preview string `json:"preview,omitempty"`
	// Text is the whole file as a turn uses it, for view, or another tool's
	// file, for import. Scrubbed, without control characters, bounded.
	Text string `json:"text,omitempty"`
	// Source is the file import read ("CLAUDE.md"). Importable, on a state
	// answer for a project with no MOCHIII.md, names the file import would read.
	Source     string `json:"source,omitempty"`
	Importable string `json:"importable,omitempty"`
	// BackupDir is where a write or an append kept what it replaced, so
	// `edits undo` can take it back, as it does a reviewed edit.
	BackupDir string `json:"backup_dir,omitempty"`
	// SkillList answers InstructionsActionSkills.
	SkillList []SkillInfo `json:"skill_list,omitempty"`
	// Fetched answers InstructionsActionSkillFetch.
	Fetched *SkillFetch `json:"fetched,omitempty"`
	// Error is why the request was not done, in words for the user.
	Error string `json:"error,omitempty"`
}
