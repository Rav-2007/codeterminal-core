# `/team` against a single agent, and a model per role — Rounds 15 and 16 (rules written 2026-12-12, before any run)

Two items of the roadmap's finishing plan ([ROADMAP.md](ROADMAP.md), "Finishing the
roadmap"): **D2**, `/team` against a single agent, and **C4**, a model per `/team` role. The
owner approved a paid comparison of about 200 requests for each on 2026-12-12. Each needs its
rules written before it runs, and these are they. The rounds are written here, not at the end
of [AGENT_WORKFLOW_EVAL.md](AGENT_WORKFLOW_EVAL.md), because another branch is adding to that
file's end. They use its harness and its protocol.

**Neither round runs beside another round on the same key.** Rounds 6b and 11–14 use the
stored NVIDIA key first. Two rounds at once would share the provider's per-key rate limit and
spoil both.

## What is the same in both rounds

- **Model:** `nvidia/nemotron-3-ultra-550b-a55b`, the stored key's model, at $0. The key
  reaches the eval on stdin only.
- **Harness:** `TestTaskSuccess` (`daemon/tasksuccess_eval_test.go`, hidden tests, no model
  judge), with no web.
- **Tasks:** the default set less `npm_no_deps`, the 13 tasks Rounds 11–14 use. npm is not on
  the trials' PATH, so that task would fail in every arm.
- **Trials:** one trial a task an arm, one trial a process (`TASK_EVAL_TRIALS=1`).
- **Protocol:** that of Rounds 7–9 and 11–14.
  - The arms take turns: odd tasks run arm 1 first, even tasks arm 2 first.
  - Three tiny probes, 3 minutes apart, run before the trials and after any `TRANSPORT`, stop
    or stall.
  - A trial whose provider stalls twice is stopped, counted lost, and charged its cap.
  - A `TRANSPORT`, stopped, contaminated or no-result trial runs again next, at most three
    tries.
- **Counted:** passes per arm, over the tasks both arms completed. Median tokens, model calls
  and seconds a trial. Trials that ran any command. Requests, from the ledger.
- **Noise:** a difference of one task either way is within noise at 13, and is reported as
  such.

## Round 15 — `/team` against a single agent (D2)

**The question.** Stage C (2026-09-28) recommended `/team` by one trial: 24 of 28 against 23
of 28, on `deepseek-v4-pro`. Round 3 then measured `/team` at 26 of 28. Both ran on another
model, before working copies, the prompt diet and every change since. Does `/team` pass more
than the single agent on the model in use today?

**The arms.**

- **S, single agent:** the shipped agent configuration.
- **T, `/team`:** `TASK_EVAL_PIPELINE=researcher,coder`, the phases a bare `/team` runs.

Both arms run on the same commit, the tip of `main` when the round starts, from a clean
checkout. A trial on any other tree is VOID.

**Ceiling: 260 requests,** probes included. S's trials have cost about 8 requests each in
earlier rounds and T's about 1.5 times that, so the round is expected at about 250. An S
trial starts only with 25 requests left, a T trial only with 40. If the ceiling stops the
round, the tasks not run in both arms are left out and reported.

**Rules.**

- **`/team` is recommended over the single agent on this model** if T passes at least 2 more
  of 13 than S. The README and `/team`'s help then say so, with the numbers.
- **`/team` is said to pass fewer** if T passes at least 2 fewer. The README says so, and every
  task T lost is diagnosed from its log.
- **Otherwise, no measured difference.** That is reported as the result. `/team` stays what it
  is, a command the person chooses.
- **In no case does a turn's shape change by itself.** Automatic shape routing was measured and
  removed twice ([MULTI_AGENT_DESIGN.md](MULTI_AGENT_DESIGN.md)).
- **Reported, not ruled:** passes per task; tokens, calls and seconds; trials that ran a
  command. Stage C found that no `/team` trial ran one, because the Coder has no
  `sandbox_exec`; this round says whether that is still the cause of T's losses.
- **VOID:** a trial on the wrong tree, or more than 2 of 13 tasks without a result in either
  arm after the re-runs.

## Round 16 — a model per `/team` role (C4)

### What is built first

Today every phase of a `/team` turn uses the turn's one model (`runOrchestrated`,
`daemon/orchestrator.go`). C4 lets a person name a different model for a role:

```json
{ "mcp": { "team_models": { "researcher": "nvidia/nemotron-3.5-super-vl-120b-a12b" } } }
```

- **A role not named uses the turn's model,** so an empty or absent `team_models` is today's
  behaviour, byte for byte.
- **One provider, one key.** A role's model is a model id at the provider in use, sent with the
  turn's own key and routing. A role cannot reach another provider, so no second key, privacy
  rule or address is involved. A backup provider ([PROVIDER_FALLBACK.md](PROVIDER_FALLBACK.md))
  answers a role as it answers any request, and says so.
- **Checked when the config loads:** a role that does not exist is a warning that names the
  four roles. A model id that is empty, too long or has control characters is refused.
- **Said where it is used.** The phase line says which model each role ran on. A turn's
  usage (`usageTally.report`, `daemon/usage.go`) names one model today; with a role model it
  names each model that answered, with its own calls and tokens.
- **The handoff fits the smaller model.** A phase's handoff is already bounded
  (`truncateHandoff`). A role whose model has a smaller window than the turn's gets the
  smaller of the two bounds.
- **The eval switch:** `TASK_EVAL_TEAM_MODELS=researcher=<model>` sets it for a run.

It is built on its own branch, with tests that fail when each rule above is removed, and a
stand-in model shows which model each phase was sent. **It merges only if Round 16 says so.**
Otherwise it is reverted, and its commit stays reachable, as H7's was
([RETRIEVAL_EVAL_TREND.md](RETRIEVAL_EVAL_TREND.md)).

### The round

**The question.** The Researcher only reads: it searches, opens files and reports. Can a
smaller, faster model do that part, with the large model kept for the Coder, without losing
passes? On a paid provider the saving would be money; on NVIDIA, at $0, it is time.

**The Researcher's model** is chosen now, before any probe: `nvidia/nemotron-3.5-super-vl-120b-a12b`.
It is the largest model the provider lists after the Ultra (12B parameters active against
55B). If it fails the tool-call probe (three tiny requests that must each return a tool
call), `nvidia/nemotron-3.5-lightning-30b-a3b` is probed instead. If both fail, the round
does not run and that is reported.

**The arms.**

- **A, one model:** `/team` (`researcher,coder`), every phase on the Ultra.
- **B, a smaller Researcher:** the same, with `TASK_EVAL_TEAM_MODELS=researcher=<the model
  above>`.

**Arm A is Round 15's arm T,** not run again, if `git diff` between the two rounds' commits
touches nothing under `daemon/` but C4's own change. That keeps the round inside its 200
requests. If anything else under `daemon/` changed, A runs again beside B, the ceiling
becomes 360, and the owner is asked before it starts.

**Ceiling: 200 requests** for arm B and the probes. A trial starts only with 40 left.

**Rules.**

- **C4 merges** if B passes at least as many of 13 as A, and B's median seconds a trial are
  at most 0.8 times A's. The README then names the pair measured, with the numbers.
- **C4 is reverted** if B passes fewer than A, or is not faster by that much. Whether the
  smaller Researcher's reports missed what the Coder needed is diagnosed from the logs of
  every task B lost.
- **Reported, not ruled:** tokens on each model; the Researcher's calls and seconds; passes per
  task.
- **VOID:** as Round 15. B on a tree other than C4's branch tip is VOID.
