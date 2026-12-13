# Implementation status — what Mochiii can do today, read off the code

**Written 2026-12-01 at `a93be0b`** (origin/main after PR #146). Every row was read off
the code at that commit, which is CONFIRMED in [`OPEN_ITEMS.md`](OPEN_ITEMS.md)'s sense
("read directly off the line cited"). Where a test exercises the behaviour, the test is
named. Nothing here was copied from another document.

**What this is for.** The evolution mandate of 2026-11-30 named twelve capability areas
(A–L below). [`ROADMAP.md`](ROADMAP.md) plans from this page, so that the plan starts
from what exists rather than from what was assumed. Other facts have other owners:
defects are in [`OPEN_ITEMS.md`](OPEN_ITEMS.md), security promises in
[`../SECURITY_MODEL.md`](../SECURITY_MODEL.md), how a request flows in
[`ARCHITECTURE.md`](ARCHITECTURE.md), and how to test in [`TESTING.md`](TESTING.md).

**How this page stays true.** A pull request that changes what a row says edits the row
in the same pull request, with the date. Citations are a file and a symbol, never a
line number ([`README.md`](README.md)'s rule: a symbol survives an edit that moves
lines).

**States.** *Built*: works end to end and is tested. *Partial*: exists, with the gap
stated. *Absent*: nothing in the code.

| Area | State |
|---|---|
| [A. Agent runtime](#a-agent-runtime--built) | Built |
| [B. Tool registry](#b-tool-registry--built) | Built |
| [C. Skills](#c-skills--absent) | Absent |
| [D. Memory](#d-memory--partial) | Partial |
| [E. Multi-agent](#e-multi-agent--partial) | Partial |
| [F. Browser automation](#f-browser-automation--absent) | Absent |
| [G. Interfaces](#g-interfaces--partial-local-only) | Partial (local only) |
| [H. Background work](#h-background-work--partial) | Partial (scheduled jobs on Linux and macOS, 2026-12-10) |
| [I. Model routing](#i-model-routing--partial) | Partial |
| [J. Security and permissions](#j-security-and-permissions--built) | Built |
| [K. Verification and recovery](#k-verification-and-recovery--built-for-long-tasks-and-specs) | Built for long tasks and specs |
| [L. Observability](#l-observability--partial) | Partial |

---

## A. Agent runtime — Built

- **One turn** is `runAgentTurn` (`daemon/agentturn.go`). It builds this turn's tool
  registry, starts any MCP servers, and runs one of three engines: a single loop
  (`runAgentLoop`, `daemon/agentloop.go`), a long task (`runLongTask`,
  `daemon/longtask.go`) or a `/team` pipeline (`runOrchestrated`,
  `daemon/orchestrator.go`).
- **The loop** alternates model calls and tool calls, and ends when the model calls no
  tool. Before every call, `budgetStop` checks ten limits: the long task's budget,
  calls per segment, `max_turn_iterations`, `max_iterations`, `max_turn_tokens`, the
  session and day spend, the deadline less a reserve for wrapping up, three identical
  repeats, a stall, and total tool output. When a limit is reached, one call with no
  tools (`wrapUpAtLimit`) answers from what was already read.
- **Stalls.** A call that repeats an earlier call and result byte for byte gets a short
  note in place of the result. `daemon/stall.go` counts lookups that found nothing: a
  note at three, a stop at five.
- **Provider failures.** `streamWithRetry` (`daemon/retry.go`) retries a transient
  failure 3 times within 45 s and a rate limit 5 times within 75 s, honouring
  `Retry-After`, and never once text has streamed. `daemon/patience.go` waits out a
  provider that goes quiet mid-task. An oversized request is shrunk and sent once more
  (`daemon/sizelimit.go`). An empty reply is retried on the same host, then on another.
- **Long tasks** (`/task`, `/debug`, `/fix`, `/refactor`, `/hunt`) run many segments of
  the loop. Each segment starts from a fresh, small context built from a ledger
  (`daemon/taskledger.go`) that is saved to the state directory after every segment.
  Default budget: 30 minutes, $0.50, 150 calls. A task stops on an accepted finish, the
  budget, two segments without progress, a provider failure, or the user.
- **The finish gate.** `finishRefusal` (`daemon/longtask.go`) accepts `finish_task` only
  when the last check ran after the last edit, passed, and was a real build or test
  (`isVerifyingCommand`, `daemon/taskmodes.go`). Test:
  `TestTheFinishGateNeedsAPassingRunAfterTheLastEdit`.

**Gaps**
- An ordinary turn has no planning step. A long task stores its plan (`update_tasks`),
  but the finish gate never looks at it.
- Replanning happens only through the correction judge's ladder (a reflection call,
  `investigate`, a stronger tier), and the judge ships in `shadow` mode, which records
  without acting (`daemon/correction.go`).
- A long task cut off by a crash, a restart or a closed terminal is offered at the next
  launch, as one line naming `/task resume` ([`RESUME_OFFER.md`](RESUME_OFFER.md),
  2026-12-10); resuming is still the user's command. Checkpoints live in memory only, and
  an interrupted ordinary turn is not saved.

## B. Tool registry — Built

- **One registry type**: `mcp.Registry`, with `Builtin`, `LaunchPlan` and `Policy`
  (`daemon/mcp/registry.go`). Every tool is an `mcp.Tool` (`daemon/mcp/mcp.go`) whose
  capability flags (`ExecutesCode`, `ReachesNetwork`, `LaunchesSubprocess`,
  `Destructive`, `Confined`) decide how it is treated. `RegisterBuiltin` enforces their
  invariants: a tool that launches a subprocess must declare a launch probe, and a tool
  that reaches the network cannot claim to be confined.
- **Built-ins** are assembled per mode by `builtinTools` (`daemon/mcpbuiltin.go`). Every
  one has an inline JSON schema with `additionalProperties: false`. They cover reading
  and search (`read_file`, `list_directory`, `grep`, `find_files`, `search_code`,
  `repo_map`, the two language-server queries), changes (`propose_edit`,
  `propose_ast_edit`, `rename_symbol`, `delete_path`, `move_path`, `restore_deleted`),
  running code (`sandbox_exec`, `run_command`), the network (`web_search`, `web_fetch`,
  `github`), history (`git_history`), and task bookkeeping (`update_tasks`,
  `record_criterion`, `record_finding`, `finish_task`, `checkpoint`, `investigate`).
- **MCP servers' tools** are merged in by `buildRegistryFrom` (`daemon/mcpruntime.go`),
  but never in plan, spec or check mode.
- **Policy** per tool is deny, ask or allow, from config. An unlisted tool asks.
  `delete_path`, `move_path`, `restore_deleted` and `run_command` always ask, whatever
  the config says (`alwaysAskTools`).
- **The menu** is capped at 24 tools (`max_advertised_tools`, ceiling 64). Over the cap,
  third-party tools are ranked by relevance to the question, and the rest stay
  reachable through `find_tools` (`daemon/toolsearch.go`). Test:
  `TestTheAdvertisedToolDefaultDoesNotExceedWhatWasMeasured`.

**Gaps**
- There is no per-tool timeout field. Built-ins bound themselves; a third-party call is
  bounded only by the turn's deadline (600 s by default).
- Arguments are not validated against the schema at run time. Each handler decodes into
  its own struct, after `daemon/argcoerce.go` repairs top-level type mismatches.
- Fixed 2026-12-01 (#148): in a long-task mode, a remote third-party tool that reaches
  the network was offered and then refused; the menu and dispatch now ask the same
  question (`withheldInMode`, `daemon/spec.go`). And six keys the loader reads, among
  them `mcp.web`, which the shipped `models.json` sets, warned "unknown key"; the known
  keys are now read off the structs (`jsonKeysOf`, `daemon/mcpconfig.go`).

## C. Skills — Partial

- **Skills v1** (2026-12-05, [`SKILLS.md`](SKILLS.md)): a `SKILL.md` in
  `~/.mochiii/skills/<name>/` or the project's `.mochiii/skills/<name>/` is read by
  the daemon inside an `os.Root` (`readSkillsFolder`, `daemon/skills.go`); its index is
  in the system message (`withSkillsAs`), the model opens one with `read_skill`
  (`builtinReadSkill`), and `/skills <name>` runs one with its `allowed-tools` as the
  turn's only tools (`skillWithholds`, in `dropsForTurn`). A project's skills follow
  the `MOCHIII.md` answer (`projectSkillsInUse`). Generic skills measured: no
  difference (`AGENT_WORKFLOW_EVAL.md` Round 7).
- **Runnable skill scripts** (2026-12-08, owner): `run_skill_script`
  (`daemon/skillscript.go`) runs a skill's `.py`, `.js`/`.mjs` or `.sh` in a sandbox
  without network, in the turn's working copy, each call asked; new text files it
  makes are offered (`stagedWorkspace.byScript`). Only where bubblewrap is usable.
  Built and tested offline. Measured in Round 8 (2026-12-08): with specific skills
  the agent passed 10 of 12 tasks against 0 of 12 without, and ran the script in
  6 of 6 trials that had one. Left: a VS Code manager.
- **Skills proposed from finished tasks** (2026-12-08, `daemon/skillpropose.go`,
  `clients/tui/experience.go`): after a task the finish gate accepted, with a change
  kept, the terminal offers it; one model call drafts a `SKILL.md` that is shown and
  written to the user's own skills only on a yes. Terminal only; never headless.
- User commands exist since 2026-12-01: a Markdown file in
  `.mochiii/commands/` (the project's, offered after the same yes as `MOCHIII.md`) or
  `~/.mochiii/commands/` (the user's) is a slash command whose body is the prompt; its
  front matter may only narrow a turn (`clients/tui/usercommands.go`). A project
  instruction file exists since the same day: `MOCHIII.md`, used after the user says yes
  (see D). Another
  tool's file (`AGENTS.md`, `CLAUDE.md`) is read only when the user asks `/instructions`
  to start from it, and never into a turn. Slash commands are a
  compiled-in catalogue (`clients/tui/slash.go`, `clients/vscode/src/slashCommands.ts`),
  and so are the long-task methods (`daemon/taskmodes.go`) and the `/team` roles
  (`daemon/roles.go`).
- **History.** An earlier skill store (its own SQLite file and CLI) was
  built, then deleted on 2026-08-12 by decision D8 ([`DECISION_PACK.md`](DECISION_PACK.md))
  because nothing called it. D8 said a capture loop would be "rewritten against
  whatever that design turns out to need".
- **Planned** in [`ROADMAP.md`](ROADMAP.md): skills proposed from finished tasks, for
  the user to review.

## D. Memory — Partial

- **Conversation memory**: `memory.db` in the state directory. It is SQLite in WAL mode,
  holding turns plus an FTS5 trigram index, at most 1000 turns per chat
  (`daemon/memory.go`, `daemon/search.go`). Prompts are stored scrubbed; tool outputs
  are never stored.
- **Saved chats** (`/save`, `/history`, `/resume`): gzipped JSON lines per project
  (`daemon/chatarchive.go`).
- **Long chats** are summarised rather than cut once the history passes 12 turns or
  256 KB (`daemon/fold.go`, hardened against forged tags by `daemon/summaryguard.go`).
  `/compact` does it on request (`daemon/chatcompact.go`).
- **Saved rules** (`/remember`, `/rules`, `/forget`) are kept per project in the state
  directory, never in the repository. They are re-read every turn and sent twice: in
  the system message and beside the question (`withUserRules`,
  `withRulesBesideTheQuestion`, `daemon/userrules.go`). Tests:
  `TestRulesBelongToOneProject`, `TestSomethingThatLooksLikeASecretIsNotSavedAsARule`.
- **Project instructions** (2026-12-01): `MOCHIII.md` at the project root, which a team
  commits. It is used only after the user says yes, once per project; the answer is kept
  in the state directory (`daemon/projectinstructions.go`). Then it is fenced into every
  turn's system message before the saved rules, with a pointer beside the question, and
  a change made outside Mochiii is used and announced once. `/instructions` writes,
  drafts (a read-only turn that may propose `MOCHIII.md` alone), imports and shows it
  (`clients/tui/instructions.go`). Tests: `TestTrustedInstructionsReachEveryRequestOfAnAgentTurn`,
  `TestTheDraftTurnWritesOnlyMOCHIIImd`, `TestTheFirstQuestionWaitsForTheAnswerAboutMOCHIIImd`,
  `TestAutoApproveStopsAtAnEditToMOCHIIImd`.
- **The code index**: 40-line chunks, local ONNX embeddings plus an FTS5 keyword index,
  fused and reranked (`daemon/chunker.go`, `daemon/vectorstore.go`,
  `daemon/lexicalstore.go`, `daemon/rerank.go`).
- **Long-task ledgers** hold the goal, plan, findings with their evidence, last check,
  files changed, spend and state (`daemon/taskledger.go`), and since 2026-12-08 the
  skills the task used; how the review of its changes ended (offered, applied, by
  auto-approve or not) is kept beside it in `review.json` (`daemon/taskexperience.go`,
  [`EXPERIENCE_DESIGN.md`](EXPERIENCE_DESIGN.md) E1).

**Gaps**
- Past long tasks are searchable by the model with `recall` (2026-12-08, `daemon/recall.go`),
  this project's only, by words, and in long tasks only (2026-12-09, after Round 9). Ordinary
  chat turns leave no ledger and are not offered it.
- The model cannot search past conversations. `/search` is the user's alone.
- A fact is remembered only when the user types it (`/remember`).
- The terminal erases its stored chat at launch (`clients/tui/freshchat.go`). VS Code
  reloads the last 12 turns.

## Headless runs (since 2026-12-01)

`mochiii -p ... --allow ... --output json` runs one question unattended
(`clients/tui/headless.go`): questions answered from `--allow` at once, exit codes
0/1/2/4/5/130, a JSON result (schema 1). The daemon enforces what such a run may
never do: `run_command`, unconfined code, unnamed third-party servers, outside
reads and in-place commands (`daemon/headless.go`), and audits its answers as
`headless_allow`. Tests: `TestAnUnattendedRunsMenuAndDispatchLeaveThemOut`,
`TestAnUnattendedRunNeverReadsOutside`, `TestAHeadlessRunWritesWhatItWasAllowed`.
Not yet: `stream-json`, `--max-usd`, `--keep-daemon`, stdin with `-p`.

## E. Multi-agent — Partial

- **`/team`** runs a sequential pipeline of roles: planner, researcher, coder, tester
  (`daemon/roles.go`). Each phase starts from the shared system message and history plus
  its own role block. Earlier phases pass on their prose only, never their tool results
  (`daemon/orchestrator.go`). A phase may run only its own role's tools, checked again
  at dispatch, and third-party tools are never admitted. Test:
  `TestAPipelinePhaseSaysWhichThirdPartyToolsItDropped`.
- **`investigate`** (long tasks only) is a read-only sub-agent with a fresh context and an
  8-call budget (`daemon/investigate.go`).

**Gaps.** Phases never run in parallel, there is no reviewer role, and an ordinary turn
has no sub-agent. **Measured** ([`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md)):
choosing the pipeline shape automatically was falsified twice and replaced by the
explicit `/team` command; `/team` in its default shape (researcher, then coder) passed
26/28 against the single agent's 23/28, at a median 56.1k tokens against 36.3k.

## F. Browser automation — through a server the user adds; none built in

- No browser engine, DOM access or screenshots. `web_fetch` is a plain GET turned into
  text without running JavaScript (`daemon/webfetch.go`, `daemon/webtext.go`).
  `web_search` reads DuckDuckGo's HTML results (`daemon/websearch.go`); when they refuse it
  (a bot check, since 2026-12-10), Wikipedia's search API and DuckDuckGo's Instant Answer API
  (`daemon/websearchkeyless.go`). No key; not a full web search, so no news.
- **Through an MCP server the user adds** (checked 2026-12-12, [`ROADMAP.md`](ROADMAP.md)): its screenshots
  reach a model that can see, and `/mcp-server keep` keeps it running between one chat's messages.

## G. Interfaces — Partial (local only)

- **Clients**: the terminal app (`clients/tui`) and the VS Code extension
  (`clients/vscode`), both talking to one daemon per project.
- **Transport**: a Unix socket (a named pipe on Windows) carrying newline-delimited
  JSON, one request per connection. The peer must be the same user, checked from
  kernel credentials before anything is read (`protocol.AuthorizePeer`, called by
  `handleConn` in `daemon/server.go`). Limits: 16 MiB per request, 60 s idle, 128
  connections (`daemon/server_limits.go`). Tests:
  `TestHandleConn_RefusesUnverifiablePeerBeforeDispatch`,
  `TestEveryAcceptSiteIsClassifiedForPeerAuth`.
- **Without the chat screen**: `mochiii --prompt "…"` answers one question, but it
  declares tool approval only when stdin is a terminal, so a script gets an answer with
  no tools (`clients/tui/oneshot.go`). `mochiii status`, `mochiii index` and the other
  daemon subcommands run without a terminal (`daemon/subcommands.go`).
- The daemon opens no network port. `proxy/` is the managed tier's hosted relay in front
  of OpenRouter, not a gateway for clients.

**Gaps.** No headless agent runs (approved as PR 7 of the terminal plan), no web
dashboard, no messaging channels.

## H. Background work — Partial

- **Scheduled jobs** (2026-12-10, [`SCHEDULER.md`](SCHEDULER.md)): `mochiii jobs add` makes a headless question
  that the system's own timer runs (systemd on Linux, launchd on macOS, Task Scheduler on Windows), capped, and recorded run by run (`clients/tui/jobsrun.go`). Only a person at a terminal adds one.
- Otherwise every model call starts from a client's request; the fold's look-ahead summary is made after a turn's connection closes (`daemon/fold.go`). There is no webhook or event trigger.
- `crontab`, `at`, `systemctl`, `systemd-run`, `launchctl` and `schtasks` cannot be added to
  `sandbox_exec`'s programs (`deniedExtraPrograms`, `daemon/mcpconfig.go`); `run_command`
  could run them, but only after the person answers yes.
- Long-task ledgers survive a restart. The next launch offers a task that was cut off,
  and says this project's new job runs (one line each in the chat). There are no
  notifications outside the chat.

## I. Model routing — Partial

- **`Route`** (`daemon/router.go`) takes the user's choice, else a tier named by an
  explicit prompt kind, else the default tier. It never guesses from the prompt's text.
  `--model` and `MOCHIII_MODEL` override everything.
- **`/connect`** ranks a provider's models and probes candidates to choose a default
  (`daemon/providermodels.go`, `daemon/providerconnect.go`).
- **Failover within a provider**: OpenRouter's `allow_fallbacks`; and after two empty
  replies in a row, the serving host is avoided for the rest of the turn
  (`daemon/agentloop.go`).
- **Local models** are found on 127.0.0.1 (Ollama, LM Studio, llama.cpp, vLLM;
  `daemon/localserver.go`) and checked for tool use, which decides chat, compact agent
  or full agent (`daemon/localprofile.go`).
- **Escalation** to a stronger tier exists for long tasks, but only with the correction
  judge `on` and `escalate_to` set (`daemon/escalation.go`). Neither is set in the
  shipped configuration.

**Gaps.** No choice by task type, complexity or cost; no fallback to another provider or
key; one model for every `/team` phase; no periodic health checks. The default tier was
chosen by a pre-registered eval rule ([`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md)).

## J. Security and permissions — Built

- **One deterministic decision chain** for every call the model asks for:
  `resolveExecutable` (`daemon/agentloop.go`). It applies the mode, the role, the config
  policy (`configPolicy.PolicyFor`, `daemon/mcpruntime.go`), the refusal of third-party
  calls carrying this machine's keys, launch probes, reads outside the project,
  placement (the working copy or the real project), grants, and last the question to
  the person. Their answer must echo the call id and the SHA-256 of the exact arguments
  (`verifyApproval`, `daemon/toolapproval.go`). Handlers check again. The model never
  decides whether a call may run. Tests:
  `TestTheApprovalAnswerEchoesTheQuestionVerbatim`,
  `TestAThirdPartyCallCarryingThisMachinesKeyIsRefusedBeforeAnyoneIsAsked`.
- **`sandbox_exec`** on Linux runs under bubblewrap, or else Landlock with seccomp, with
  an egress filter for cloud-metadata and link-local addresses, and memory and process
  limits where systemd can enforce them (`daemon/mcp/sandbox.go`,
  `daemon/mcp_exec.go`). Test: `TestSandboxExecUnderLandlockRunsBuildsAndRefusesEscapes`.
- **Secrets.** A pattern scrubber runs on every outbound path (`daemon/scrub.go`), and a
  literal scrubber matches this machine's own keys in raw and encoded forms
  (`daemon/credscrub.go`). File-name rules keep secret files out of reads, the index
  and edits (`MatchesSecretName`, `editapply/secret.go`).
- **Untrusted text.** Ten protected tag families are neutralised before anything is
  wrapped in them (`neutralizeDelimiters`, `daemon/context.go`). Test:
  `TestEveryEnvelopeTagIsNeutralized`.
- **Audit.** `.mochiii/logs/toolcalls.jsonl` gets one record per dispatch decision,
  holding a hash of the arguments, never the arguments (`daemon/toolaudit.go`).

**Gaps**
- No sandbox on macOS or Windows. `sandbox_exec` says so, and runs unconfined there.
- `run_command`'s environment drops this product's key variables but is otherwise the
  user's own, and the command can read `~/.mochiii`. The read tools' refusal of that
  folder (`refusedPlace`, `daemon/outsideread.go`) does not cover a shell.
- The audit log ignores a failed write, and does not record applying or undoing an
  edit.
- What each control promises, and does not: [`../SECURITY_MODEL.md`](../SECURITY_MODEL.md).

## K. Verification and recovery — Built for long tasks and specs

- **The working copy.** A turn's edits and commands happen in a private copy, and at the
  end the net diff is offered for review, saying whether the last check ran after the
  last edit (`WorkingCopyInfo.Stale`; `daemon/stage.go`). Test:
  `TestAStaleCheckIsReportedAsStaleNotFailed`.
- **Undo** for applied edits, a trash for deletes, and checkpoints inside a long task.
- **Error classes** for model failures (`daemon/modelerror.go`) and check outcomes
  (`daemon/checkparse.go`).
- **Hard gates**: the long-task finish gate (A), and `/spec check`'s `record_criterion`,
  which counts a criterion as met only with a passing check after the last edit or a
  real `file:line` (`daemon/spec.go`).

**Gaps.** An ordinary turn reports what was checked but does not gate on it. The
correction judge (`daemon/correction.go`) ships in `shadow` mode.

## L. Observability — Partial

- **`/usage`**: provider-billed tokens and cost per turn, never estimated
  (`daemon/usage.go`).
- **Spend limits**, enforced in the daemon before any model call: a session stops at
  3,000,000 tokens or $1, a day at 15,000,000 tokens or $5, with a warning at 80%
  (`daemon/spend.go`). Test: `TestASessionIsRefusedAtItsLimitAndSaysHowToGoOn`.
- **`mochiii status`**: health and counters from a running daemon (`daemon/status.go`).
- **Per-call audit records** with duration and outcome (J). A `-tags trace` build writes
  a JSON-lines trace ([`EXECUTION_TRACE.md`](EXECUTION_TRACE.md)).

**Gaps.** No per-tool metrics; nothing lists the turns or long tasks running right now;
no request ids inside the daemon.
