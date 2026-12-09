# Experience — design

**Status: approved by the owner 2026-12-08, with every default below; built in the
order E1, E2, E3, one pull request each. E1, E2 and E3 built 2026-12-08; Round 9 not
run.** Roadmap item P2
"Experience" ([`ROADMAP.md`](ROADMAP.md)).

## What it is for

Mochiii forgets what worked. A long task (`/fix`, `/debug`, `/refactor`, `/hunt`,
`/task`) leaves a ledger behind, but nothing reads it again once the task is over,
and the next task of the same kind starts from nothing. This item lets later work
use earlier work, in two ways the person can see:

- **`recall`**: a read-only tool the model can call to look up this project's past
  tasks: what was wrong, what fixed it, which command proved it.
- **Skills proposed from finished tasks**: when a task passed its checks and you kept
  its changes, Mochiii offers to save how it was done as a skill. You read the skill
  in full and it is written only on your yes.

It moves two milestones: 3, keeping useful context across sessions, and 4, creating
and reusing skills. Round 8 measured that a specific skill helps (10 of 12 tasks
passed with one, 0 of 12 without), so skills written from real work in this project
are the natural next step.

## What exists today

- **Ledgers** (`daemon/taskledger.go`), one per long task, under
  `StateDir()/tasks/<workspace tag>/<id>/`, never in the project. Each holds the goal,
  plan, findings with their evidence, the last check (command, passed, whether it ran
  after the last edit), files changed, spend, how the task ended (`State` and
  `Detail`) and its summary.
- **The finish gate** (`finishRefusal`, `daemon/longtask.go`): a task is `finished`
  only after a passing check with no edit since.
- **Skills v1** ([`SKILLS.md`](SKILLS.md)): `SKILL.md` folders, an index in the
  system message, `read_skill`, and `/skills add`, where the daemon fetches and
  parses a skill and the terminal shows it and writes it only on the user's yes.

## The work, in three pull requests

### E1. The ledger records the skills a task used and what you kept

Two fields added to the ledger. The format version stays 1, as when `Correction` was
added: an older ledger loads with the fields empty.

- **`Skills`**: each skill the task used, its source (yours or the project's) and
  how: opened with `read_skill`, run with `/skills <name>`, or a script run with
  `run_skill_script`.
- **`Outcome`**: what you did at the end-of-task review: how many changes were
  offered and how many you applied. The terminal applies a review itself, so it
  tells the daemon afterwards with one small new request. Before E1 the daemon never
  learns whether you kept the work.
  *As built:* the request is a task action, `reviewed`, and the outcome is kept in
  `review.json` beside the ledger rather than in it, because "the latest task" for
  `/task resume` is the ledger saved last, and reviewing an old task must not change
  which one that is.

How a task ended is already recorded (`State`, `Detail`); nothing is added for it.

### E2. `recall`: a read-only tool over this project's past tasks

- **Takes** a short query, and returns at most 3 past tasks.
- **Reads only this project's ledgers**, the same folder `/task resume` uses, never
  another project's. Bounded: the newest 200 ledgers, each already capped at 1 MB.
- **Ranks by shared words** across the goal, summary, findings, files and check
  command, newest first on a tie. No embeddings: ledgers are small text, and recall
  must not depend on the index being built.
- **Returns, per task**: its date and mode; how it ended; the check that proved it
  (command, passed, after the last edit); what you kept at review; up to 10 files
  changed; the summary; up to 5 findings. Diffs are not returned.
- **Every line comes with its source**, e.g. "task 20261208-141502-a3f9: finished;
  `go test ./...` passed after the last edit; you applied 4 of 4 changes", so the
  model can weigh it and you can check it.
- **Treated as untrusted text.** What a ledger holds was written by the model and
  by tools, so it is passed through `neutralizeDelimiters` and fenced as reference,
  exactly as each segment's `<task_state>` is today.
- **Offered in long tasks only, when this project has a saved task** other than the
  one running (the owner, 2026-12-09, after Round 9). Elsewhere it is not registered,
  so the system message and the tool list stay byte-identical to the ones before it.
  It competes for the 24-tool menu like any other tool.
  *As built:* registered only then, as designed: registered-and-withheld (as
  `read_skill` is) was tried and dropped, because the advertised cap keeps every
  registered built-in and cuts only third-party tools, so a withheld built-in still
  costs a user's MCP tool its slot. Each task
  is its own `<recalled_task>`, a family registered in `protectedTagFamilies`, and
  the result is `PreNeutralized` as `web_fetch`'s is, so the fence survives the
  result's rendering. The task running now is left out.

### E3. A skill proposed from a finished task, written only on your yes

- **When it is offered**: in the terminal, after a long task's review, if the task
  ended `finished` (the finish gate accepted it) and you applied at least one change.
  One line, default no: "Save how this was done as a skill? y/n". It is asked once
  per task; `/task skill <id>` makes the same offer later.
- **On yes**, the daemon makes one model call on your provider (about one ordinary
  call's cost) with the task's ledger fenced as data: goal, plan, findings, the check
  command, files changed, summary. It asks for a `SKILL.md`: a name, when it applies,
  the steps, and the check that proves the work.
- **The draft is parsed by the skills parser**, with the same bounds. It can only be
  a `SKILL.md`: no scripts, no other files, and no `allowed-tools`, so a proposal
  cannot carry anything that runs.
- **You read all of it** in the review `/skills add` already uses, headed "written
  by the model from task <id>". Yes writes `~/.mochiii/skills/<name>/SKILL.md`. An
  existing name is never overwritten: you are asked for another. No writes nothing,
  and nothing is kept.
- **Never in headless runs** (nobody is there to read it), and not yet in VS Code:
  its port goes on the client-parity list.

*As built:* the yes sends a task action, `skill`, on the ordinary prompt path, after
the spending limits are checked and the model is chosen; the draft returns on the
turn's Done and goes into `/skills add`'s own review. The daemon refuses a task
that did not finish, was never reviewed, had nothing kept or is running, and any
unattended connection, before any model call. The task reaches the model as
`recall` renders it, in its fence, now with its plan.

**The risk, stated:** the draft is built from text the model and tools wrote during
the task, so a planted instruction could reach it. The defences are that you read the
whole skill before it exists, that a skill can only narrow a turn, never widen one,
and that no script is ever proposed.

## How it is measured

- **Offline, for every guard**: a test that fails when the guard is removed: this
  project only, the fence, the bounds, no write without a yes, no offer unless the
  gate accepted the task and you kept a change, never headless, and the system
  message unchanged with no saved tasks.
- **A live run in a scratch home** with a scripted model and no key: a task finishes,
  the offer appears, the skill is written on yes, a second task's `recall` finds the
  first.
- **Round 9, paid, asked first.** Pairs of tasks of one kind in the task-success eval.
  Arm A runs the second task with nothing from the first; arm B runs it with the skill
  the first task's proposal produced, and with `recall`. Measured: pass rate, tokens,
  and how often B opened the skill. The rule and the expected cost are written in
  [`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md) before the run, and the run waits
  for the owner's yes on that cost.

## Engineering notes

- New code goes in new files (`recall.go`, `skillpropose.go`, and the terminal's
  `skillpropose.go`). `chat.go`, `slash.go` and `inline.go` stay line-neutral: lines
  added to them have cost the retrieval eval gated questions before.
- The new request (E1's review outcome, E3's draft) is a protocol addition with a
  discriminator, like `rules`. An older daemon refuses it cleanly.

## Decisions for the owner

The owner chose the default for each, 2026-12-08 (1-3 asked; 4 stated in the
approved design).

1. **Where an accepted skill goes.** Default: your own folder, `~/.mochiii/skills/`.
   Alternative: the project's `.mochiii/skills/`, shared with everyone who clones it.
2. **When the draft is written.** Default: only after your yes, so a task you do not
   want a skill from costs nothing. Alternative: drafted after every finished task,
   ready to read.
3. **What `recall` searches.** Default: this project's tasks only. Alternative: every
   project on this machine.
4. **Where `recall` is offered.** Decided 2026-12-09: long tasks only. Round 9 offered
   it in every turn, and none of the 13 turns that had it called it.

## Not in this design

- Ordinary chat turns write no ledger, so they feed neither `recall` nor proposals.
- No background process mines past work, and nothing becomes live without your yes.
- No change to how a task decides it is finished.
