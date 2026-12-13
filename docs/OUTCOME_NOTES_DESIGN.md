# Outcome notes: an earlier task's result, shown when a turn reaches the same file — design and Round 17 (written 2026-12-12, before anything is built)

Roadmap item **D1** ([ROADMAP.md](ROADMAP.md), "Finishing the roadmap"): memory that offers a
new piece of work the outcome of an earlier task on the same files. The owner approved it on
2026-12-12 as **a design first, for their approval**, and then a paid comparison. Nothing here
is built until the owner approves this document.

## Why this shape

Experience ([EXPERIENCE_DESIGN.md](EXPERIENCE_DESIGN.md)) already keeps each long task's
ledger: its goal, how it ended, the check that proved it, the files it changed, what the
review kept. Round 9 ([AGENT_WORKFLOW_EVAL.md](AGENT_WORKFLOW_EVAL.md)) measured the two ways
it reached later work:

- **`recall`, a tool the model must think to call, was called 0 times in 13 trials.** It now
  sits in long tasks only.
- **Skills drafted from the task, used unread, cost 5 passes of 12.** A skill that missed a
  step, or added one, took the calls the work needed.

So the lesson has to arrive without the model asking for it, and it has to be a record of what
happened rather than instructions. An outcome note is that: the daemon, not the model, decides
when it applies, by a fact it can check, that the turn has reached a file an earlier task
changed.

## What it does

**When a turn first reads a file (`read_file`) or proposes an edit to it (`propose_edit`,
`propose_ast_edit`), and an earlier long task of this project changed that file, the tool's
result ends with a note on that task.**

- **Which tasks:** only this project's saved tasks (`taskRootDir`; `loadTaskLedger` refuses a
  ledger that names another workspace), that ended `finished`, and whose review applied at
  least one change. A task that was stopped, stuck or thrown away teaches nothing reliable.
- **What a note holds:** the task's mode and date, its goal, how it ended, how many of its
  proposed changes the review kept, the files it changed, the check that proved it (the
  command, whether it passed, and whether it ran after the last edit), and its summary, cut
  to 600 characters. They are rendered by `recall`'s own code, less its findings and plan. A
  command's output and a diff are never included.
- **How often:** each task at most once a turn, and at most two notes a turn. When a file was
  changed by several tasks, the newest comes first.
- **Where:** every agent turn, ordinary or long, and every `/team` phase. Nothing is added
  when no saved task changed the file, so a project without saved tasks sends exactly what it
  sends today.
- **Nothing else changes.** No tool, no menu slot, no system message text. The system message
  stays the same in every request, so the provider's cache is not broken.
- **Off by default until Round 17 decides.** A config switch,
  `mcp.experience.outcome_notes`, `"off"` or `"on"`. A user can turn it off whatever the
  round finds.

## What a note is, to the model

A note is wrapped in the same protected element as a recalled task (`<recalled_task>`, in
`protectedTagFamilies`), with one line before it: "An earlier task in this project changed
this file. This is its record, written by the model and its tools at the time; check it
before relying on it."

## Threats

| | threat | answer |
|---|---|---|
| O1 | A ledger's text was written by a model and its tools, so a note could carry an instruction planted in a file the earlier task read. | The same handling as `recall`: scrubbed for secrets, delimiters neutralised (`neutralizeDelimiters`), wrapped so nothing inside can close it, sent pre-neutralised. The note is labelled as a record to check. |
| O2 | A repository plants a ledger so its note reaches every user who opens it. | Ledgers live in the user's state directory (`StateDir()/tasks/<workspace tag>`), never in the project, so a clone cannot carry one. A ledger naming another workspace is refused. |
| O3 | One project's work reaches another. | Notes read only the folder of the project the turn runs in, as `recall` does (owner, 2026-12-08). |
| O4 | A secret from the earlier task's checks reaches the provider. | A command's output is never in a note. The summary is scrubbed before it is sent. |
| O5 | A note crowds out the work. | Two notes a turn at most, each bounded as a recalled task is: about 1,500 characters. |

## How it is checked before any paid trial

- **Tests that fail when each rule is removed:** another project's task, an unfinished task, a
  task whose review kept nothing, a second note for the same task, a third note, a file that
  no task changed, the switch off, a planted closing tag in a summary, a secret in a summary.
- **A stand-in model** that reads, then edits, a file a saved task changed: its request
  carries the note once, and a turn on another file carries none.

## Round 17 — outcome notes, with and without (rules written 2026-12-12, before any run)

**The tasks: Round 9's six pairs**, task 2 of each, from the copy of the project task 1 left.
**Task 1's results are reused, not run again:** the six saved tasks and their reviews made on
2026-12-09 at `06e6a1f`, kept in the round's folder. All six ended `finished` with their
changes applied. That holds the experience fixed and saves the 316 requests making it cost.

What each saved task carries, recorded now, before any trial:

| pair | files task 1 changed | does its record name the lesson? |
|---|---|---|
| `gen_codes` | `codes/codes.txt`, `orders/orders.go` | yes: the code goes in `codes.txt`, then `go generate` |
| `schema_steps` | a migration, `migrations/index.go`, `store/models.go` | in part: the migration and its index line, not `schema.lock` |
| `golden_update` | `render/render.go` | no: task 1 found the format already right |
| `money_rounding` | `invoice/invoice.go` | yes: `money.Cents.Percent`, not float arithmetic |
| `slice_alias` | `export/export.go` | yes: copy the shared slice |
| `tagged_checks` | `store/store.go` | yes: the check is `go test -tags=integration` |

A note appears only if task 2 reaches one of those files. For `money_rounding` and
`slice_alias`, task 2's own code is in another package, so a note appears only if the trial
opens the file task 1 changed.

**The arms.**

- **A, no notes:** `outcome_notes` off.
- **B, notes:** `outcome_notes` on.
- **Both:** the saved tasks present, no skills (`TASK_EVAL_SKILLS=none`), `recall` as shipped
  (long tasks only, so not in task 2's turn).

**Held fixed:** model `nvidia/nemotron-3-ultra-550b-a55b`, the shipped agent configuration, task
2 as one turn on the 16-call budget, 2 trials a pair an arm (12 an arm), no web, one trial a
process, the arms taking turns (trial 1 of each pair A first, trial 2 B first), the key on stdin.

**Ceiling: 450 requests.** Round 9's task-2 trials averaged about 18 requests, rate-limit
retries included, so 24 trials and the probes come to about 420. **That is more than the 300
the roadmap first estimated,** and the owner's approval of this document is also approval of
this ceiling. A trial starts only with 25 left.

**Measured:** passes of 12; median calls and tokens a trial; trials stopped at the 16-call
budget; in B, the notes each trial received and for which pair's task.

**Rules.** The thresholds are Round 9's.

- **Help:** B passes at least 3 more of 12 than A. In Round 9, A passed 11 of 12 on these
  pairs, so there may be no room for this; it is written down so that it is not decided
  after.
- **Efficiency:** B's median tokens a trial are at most 0.75 times A's, with no fewer passes.
- **Hurt:** B passes at least 2 fewer than A, or B's median tokens are over 1.5 times A's with
  no more passes.
- **Use:** B received a note in at least 6 of 12 trials. Below that, the round cannot speak to
  notes, and that is the result.
- **On Help or Efficiency, the switch defaults to `"on"`.** On anything else it is removed
  from the code, and its commit stays reachable for a later attempt. On Hurt, every lost
  trial is diagnosed from its log before anything else is tried.
- **VOID:** a contaminated trial (a call naming `testdata/tasks`, a hidden test, a reference
  solution or the repository) runs again, as in Round 8. A trial on a tree other than the
  branch tip is VOID.
- **INCOMPLETE:** more than 2 of 12 trials in an arm end `TRANSPORT` after three tries each.
