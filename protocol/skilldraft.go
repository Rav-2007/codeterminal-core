package protocol

// A SKILL PROPOSED FROM A FINISHED TASK (2026-12-08, docs/EXPERIENCE_DESIGN.md,
// E3).
//
// After a long task finished with a passing check and the person kept its
// changes, the terminal offers to save how it was done as a skill. On a yes it
// sends TaskActionSkill for that task: the daemon makes ONE model call that
// writes a SKILL.md from the task's ledger, parses it with the skills parser,
// and answers with it in TokenExtras.SkillDraft. Nothing is written by the
// daemon; the client shows the draft as /skills add shows a fetched skill and
// writes it only on the user's yes.

// TaskActionSkill drafts a skill from Task (an ID, or TaskLatest). The daemon
// refuses a task that did not finish, whose changes were not kept, one that is
// running, and any unattended connection (CapUnattended).
const TaskActionSkill = "skill"
