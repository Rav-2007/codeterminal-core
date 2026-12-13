# Roadmap — the current plan

**The current plan since 2026-12-01.** It supersedes
[`ULTRA_MASTER_PLAN_2026-08-08.md`](ULTRA_MASTER_PLAN_2026-08-08.md), whose subject,
packaging, has shipped (see [`RELEASE_NOTES.md`](RELEASE_NOTES.md)).

**What this page owns:** the direction, the order of work, why each item is where it is,
how each is measured, and the owner's decisions behind them. **What it does not:** each
item's engineering detail and history ([`../BACKLOG.md`](../BACKLOG.md)), defects
([`OPEN_ITEMS.md`](OPEN_ITEMS.md)), what exists today
([`IMPLEMENTATION_STATUS.md`](IMPLEMENTATION_STATUS.md)), and each item's design, which is
written and approved before the item starts. When an item ships or moves, its row here
changes in the same pull request.

---

## Direction — the owner's decisions, 2026-11-30

The owner set an evolution mandate: twelve capability areas (the A–L of
[`IMPLEMENTATION_STATUS.md`](IMPLEMENTATION_STATUS.md)) and ten milestones. Three
decisions frame how Mochiii pursues it:

1. **A coding-first operator.** Autonomy, memory, skills, scheduling and verification all
   serve one outcome: software work finished and proven by its tests. Messaging and other
   channels come later, as thin layers over headless runs. Mochiii does not set out to be
   a general personal assistant.
2. **One roadmap.** The terminal plan approved on 2026-11-27 (seven pull requests; the
   first merged as #140) is folded in. Its project instructions, user commands and
   headless runs are the first track here, because skills and scheduling build on them.
   Its `@file` mentions, rewind and images are built ([`MENTIONS.md`](MENTIONS.md), [`REWIND.md`](REWIND.md), [`IMAGES.md`](IMAGES.md)); nothing of it stays queued.
3. **Working documents in the repository, competitive strategy outside it.** This page,
   [`ARCHITECTURE.md`](ARCHITECTURE.md), [`IMPLEMENTATION_STATUS.md`](IMPLEMENTATION_STATUS.md)
   and [`TESTING.md`](TESTING.md) live here and link to the existing
   [`../SECURITY_MODEL.md`](../SECURITY_MODEL.md) and [`RELEASE_NOTES.md`](RELEASE_NOTES.md)
   rather than copying them.

## The rules every item follows

- **Nothing that works is replaced** without a measured reason.
- **The daemon's deterministic decision chain stays the only authority** on what may run
  (`resolveExecutable`). No model judges whether a command is safe.
- **Text can narrow a turn, never widen it.** Project instructions, user commands and
  skills follow the rule `/team` phases already follow
  ([`ARCHITECTURE.md`](ARCHITECTURE.md), section 4).
- **What the agent writes for its own later use is proposed, never silently live.** A
  remembered fact or a new skill reaches the person as something to accept.
- **"Done" means a passing check after the last edit**, as the long-task finish gate
  already requires, not the model saying so.
- **A default changes only after a measurement**, with its rule written down before the
  run. A paid run needs the owner's yes first, because the owner's key pays.

## The ten milestones, today

| # | Milestone | Today | What closes it |
|---|---|---|---|
| 1 | Completes multi-step tasks with many tools | **Met.** Long tasks and the finish gate; the task-success eval's Stage B passed 50/56 on the default model ([`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md)) | — |
| 2 | Discovers and selects capabilities | **Mostly met.** `find_tools`, a 24-tool menu ranked by relevance | the long-task menu fix (P1) |
| 3 | Keeps useful context across sessions | **Partial.** Saved rules; project instructions (`MOCHIII.md`, 2026-12-01); VS Code's reloaded history; summaries instead of cuts; `recall` over this project's past long tasks (2026-12-08) | Round 9's measure of `recall` and proposed skills |
| 4 | Creates, tests and reuses skills | **Partial.** User commands from `.md` files (2026-12-01); Skills v1, SKILL.md with `read_skill` (2026-12-05); a skill's own scripts, run sandboxed without network (2026-12-08); skills proposed from finished tasks (2026-12-08); measured: specific skills 10 of 12 against 0 of 12 (Round 8), generic ones no difference (Round 7) | the task-success comparison (Round 9) |
| 5 | Delegates to specialist agents | **Partial.** `/team`, `investigate` | measured only; no build planned yet |
| 6 | Works through several interfaces | **Partial.** Terminal, VS Code | headless runs (P1); channels last (P4) |
| 7 | Runs persistent background work | **Partial.** Scheduled jobs on Linux and macOS (2026-12-10) and Windows (2026-12-11), [`SCHEDULER.md`](SCHEDULER.md) | runs while logged out; a run watched on a Windows desktop |
| 8 | Recovers from failure and verifies its results | **Met for long tasks**; reported but not gated elsewhere | resume offered after a restart (P2, built 2026-12-10) |
| 9 | Operates securely, locally and remotely | **Met locally**; no remote execution, by design | rules for unattended runs (P1) |
| 10 | Shows measurable improvement | **The measuring exists**: CI's retrieval eval on every pull request, the task-success eval | every item below names its measure |

## Order of work

Ordered by dependency, then by value. Every item after P0 gets its own written design and
the owner's go before it starts.

| Priority | Item | Why here | Measured by |
|---|---|---|---|
| **P0** | These four documents, and corrections to the ones that had drifted from the code | the ground truth the rest is planned from | the docs gates; the eval's advisory cost, reported |
| **P0** | **Built 2026-12-01.** **Project instructions**: `MOCHIII.md`, `/instructions`, and a trust decision asked once per project (designed and approved 2026-11-27) | memory a project carries, and the trust gate commands and skills reuse | tests that fail when each guard is removed; a live run in a scratch home; an instruction-following check on the owner's model, asked first |
| P1 | **Fixed 2026-12-01 (#148).** In long-task modes, a remote MCP tool that reaches the network was offered and then refused; keys the loader reads warned "unknown key" | wasted calls in `/fix` and the other task modes; a false warning | a failing test first, for each |
| P1 | **Built 2026-12-01.** **User commands** from `.mochiii/commands/*.md` (approved 2026-11-27) | the loader and trust that skills reuse | the approved design's tests |
| P1 | **Built 2026-12-01; finished 2026-12-07** (`--max-tokens`, `--max-usd`, `--output stream-json`, text piped in, `--keep-daemon`). **Headless runs** with rules for unattended use (approved 2026-11-27): an allow-list from flags, a never-list the daemon enforces, limits the daemon ends a run at, `--task` included | interfaces beyond the chat, and the base for scheduling | the approved design's tests; one CI run on a throwaway branch, asked first |
| P1 | **Skills v1** (built 2026-12-05, [SKILLS.md](SKILLS.md)): SKILL.md files from `~/.mochiii/skills/` and the project's `.mochiii/skills/`, an index in the system message, a `read_skill` tool to open one; a skill can only narrow, apart from running its own scripts (`run_skill_script`, built 2026-12-08: sandboxed, no network, every call asked) | reusable procedure, the core of milestone 4 | done: Round 7, generic skills, no difference; Round 8, specific skills and scripts, 10 of 12 passed against 0 of 12, the right skill found in 12 of 12 ([AGENT_WORKFLOW_EVAL.md](AGENT_WORKFLOW_EVAL.md)) |
| P1 | **One auto-approve rule, decided in the daemon** (built 2026-12-07, owner chose the terminal's rule, `daemon/autorule.go`): every question carries the rule's answer; the terminal and VS Code follow it, and the daemon refuses an auto yes it did not give | the terminal and VS Code decided differently; the level the mandate calls "supervised" needs one rule | done; VS Code Auto now asks before every command, as the terminal does |
| P2 | **Designed and approved 2026-12-08 ([`EXPERIENCE_DESIGN.md`](EXPERIENCE_DESIGN.md)); E1, E2 and E3 built 2026-12-08** (ledgers record the skills used; the terminal reports what the review kept; `recall` over this project's saved tasks; a skill offered from a finished, kept task, written only on a yes). Round 9 measured it 2026-12-09: with the drafted skills and `recall`, 6 of 12 tasks passed against 11 of 12 without, and `recall` was never called, so it is now offered in long tasks only. **Experience**: the stop reason and the skill used added to long-task ledgers; a read-only `recall` tool over them, with provenance; skills proposed from tasks the finish gate accepted, reviewed as a diff | learning from what worked, without a background process rewriting memory | how often a skill is reused, and the pass rate with it against without |
| P2 | **Built 2026-12-10 for Linux and macOS, 2026-12-11 for Windows ([`SCHEDULER.md`](SCHEDULER.md)).** **Scheduler**: jobs the user defines, run as headless turns by the operating system's own timer; a check before any model call; a ledger of runs; the agent can never create a job | background work | a real timer firing a job in a scratch home; a missing key stopping a job before it spends |
| P2 | **Built 2026-12-10 ([`RESUME_OFFER.md`](RESUME_OFFER.md)).** **Resume offered** for a long task a restart interrupted: one line at launch for the latest task a crash, a restart or a closed terminal cut off, once per interruption, with `/task resume`, `/task review` and `/task discard` | recovery | a restart drill |
| P2 | **Built 2026-12-12 ([`PROVIDER_FALLBACK.md`](PROVIDER_FALLBACK.md)); raised from P3 after a real report of a free plan's daily limit.** **A backup provider**: a second key (`/connect backup`), else a model server on this computer, asked only when the provider in use can't answer, and the answer says so | an outage or a spent limit stopped every question | stand-in providers for each rule, each rule removed in turn and caught; a drill in a scratch home |
| P3 | A model per `/team` role; the correction judge turned on | routing and verification | each only through a pre-registered paid comparison |
| P3 | **Checked 2026-12-12; both gaps it found built the same day.** A browser through an MCP server the user adds (Playwright's, driving the Chromium already installed): open a page, read it, go back, take a screenshot, close, all within one request, with nothing left running after; 6 of its 25 tools fit the menu and `find_tools` reaches the rest. The owner's decisions on the two gaps: a screenshot now reaches a model that can see, as an attached image does (#204); and `/mcp-server keep <name>` keeps the browser running between the messages of one chat, until a new chat, a change to it, 15 minutes unused or the daemon stopping ([`MCP_KEEP_RUNNING_DESIGN.md`](MCP_KEEP_RUNNING_DESIGN.md)) | browser work without a new dependency | done: a harness test in a scratch home, a stand-in model, no spend; the keep-alive's own harness run (same browser across two messages, a fresh one in a new chat) |
| P4 | Messaging channels as thin adapters over headless runs, after a threat model for them | the last interface | — |

## Not planned

- **A model judging whether a command is safe.** The decision stays deterministic.
- **Memory or skills that become live without the person seeing them.**
- **A browser engine, or any other new system dependency, inside Mochiii.**
- **Channels before headless runs and their rules exist.** A channel is untrusted input
  reaching the agent, and it needs the unattended rules first.

## Finishing the roadmap — the plan of 2026-12-12

The owner's instruction of 2026-12-12: **no release until they say; finish the roadmap first.** The remaining work, in the order it is taken. A paid run waits for the owner's yes, and so does any item without an approved design.

| Phase | Item | State |
|---|---|---|
| A | Land the open pull requests | Done 2026-12-12. Still open: a scheduled job watched on a Windows 10 or 11 desktop, which needs a Windows PC |
| B | The NVIDIA comparisons R11–R14, approved earlier | **Not run.** On 2026-12-13 the owner stopped further trials in the parallel session that held them. Their candidate changes (shorter tool descriptions, budgets per model, stubbing old tool results) are not merged; the prompt diet (#188) stays as shipped on its primary check |
| B | Edit-shaped retrieval, measured again on today's code | Done: the rebuilt eval delivered the line to fix in 4 of 12 cases, so H6 is real (#208). The structural fix for it (H7, following the failing test's calls) was built and measured: B2 went from 4 to 7, but the holdout gained only 1 of the 2 required, so it is **not shipped** (#210, recorded in [`RETRIEVAL_EVAL_TREND.md`](RETRIEVAL_EVAL_TREND.md)) |
| C1 | A backup provider | Built ([`PROVIDER_FALLBACK.md`](PROVIDER_FALLBACK.md)); `/connect backup` in VS Code too |
| C2 | VS Code parity: `/instructions`, `/commands`, `/skills`, `/connect backup` | Built |
| C3 | A browser through a user-added MCP server | Checked; screenshots reach the model; the opt-in keep-alive is built (#209, [`MCP_KEEP_RUNNING_DESIGN.md`](MCP_KEEP_RUNNING_DESIGN.md)) |
| C4 | A model per `/team` role | **Not built.** On 2026-12-13 the owner chose to stop after D2, to spare the laptop the builds. What it would build and Round 16's rules are kept in [`TEAM_ROUNDS.md`](TEAM_ROUNDS.md) for later |
| C5 | The correction judge turned on | **Measured 2026-12-12 in the parallel session (Round 5, on NVIDIA): 16 of 18 trials in both arms, so the judge stays in shadow mode, the default.** That record is on a branch not yet merged. Its harness did not keep the task ledgers, so the restore and re-check defect checks were not proved |
| D1 | Memory: the outcome of an earlier task on the same files offered to a new one | **Designed, not built** ([`OUTCOME_NOTES_DESIGN.md`](OUTCOME_NOTES_DESIGN.md), with Round 17's rules). On 2026-12-13 the owner chose to stop after D2 |
| D2 | `/team` against a single agent | **Measured 2026-12-13 (Round 15, [`TEAM_ROUNDS.md`](TEAM_ROUNDS.md)): no measured difference.** 8 of 10 for the single agent, 7 of 10 for `/team`, at 1.36 times the tokens and 1.56 times the time. `/team`'s Coder cannot run a command, and it asked to 21 times |
| E1 | Scheduled jobs, the rest of [`SCHEDULER.md`](SCHEDULER.md)'s "Not built": applying a job's proposed changes, desktop notifications, runs while logged out | Designed in [`SCHEDULER_NEXT_DESIGN.md`](SCHEDULER_NEXT_DESIGN.md). The owner chose applying a job's changes (built 2026-12-12, `mochiii jobs apply`, #215); notifications and logged-out runs are not built |
| E2 | Messaging channels, as thin adapters over headless runs (P4) | Threat model written ([`CHANNELS_THREAT_MODEL.md`](CHANNELS_THREAT_MODEL.md)); the owner decided "not now" on 2026-12-12 |

**What is left (2026-12-13).** Only items the owner put off, and one check that needs other hardware:

- **C4 and D1:** designed, with their rules written. They wait for the owner.
- **E1's notifications and runs while logged out, and E2's messaging channels:** the owner said "not now".
- **A scheduled job on a Windows 10 or 11 desktop:** it needs a Windows PC.
- **`/team`'s Coder running commands:** the candidate Stage C and Round 15 point to. Not built.
- **Round 5's record:** it is on the parallel session's branch, and that branch is not merged.

A release is proposed only after the owner says the roadmap is done.
