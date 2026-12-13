# Agent workflow eval — did the agent get the job done?

The yardstick for the agent-workflow plan (working copy → specs → build from spec →
grounded planner). One number, graded without a model judge:

> **Task success** — the share of trials where, after applying every edit the agent
> proposed (as a user pressing `y` on each), the task's *hidden* tests pass.

Harness: [`daemon/tasksuccess_eval_test.go`](../daemon/tasksuccess_eval_test.go)
(`-tags eval`). Small projects in [`daemon/testdata/tasks/`](../daemon/testdata/tasks/):
14 in the default set, and the 6 of Round 4's long set. Each has a prompt, hidden tests
the model never sees, and a reference solution. `TestTaskFixturesAreValid` (no model, no
key) proves every check **fails** on the untouched project and **passes** on the solution
applied through the real edit path — so no task can be passed by doing nothing, and no
check is impossible.

The run uses the product's own configuration: `models.agent.json` (tool policies,
budgets), the production system prompt, the turn setup `runAgentTurn` uses
(`newTurnSink`), and the real model. Raw results, one JSON line per run:
[`agent_workflow_eval.jsonl`](agent_workflow_eval.jsonl).

```
export PATH=$HOME/.local/go/bin:$PATH
MOCHIII_API_BASE=https://openrouter.ai/api/v1 MOCHIII_API_KEY=... \
  go test -tags eval -run 'TestTaskSuccess$' -v -timeout 120m ./daemon
```

Knobs: `TASK_EVAL_TRIALS`, `TASK_EVAL_ONLY`, `TASK_EVAL_TIER`, `TASK_EVAL_MAX_TOKENS`,
`TASK_EVAL_MAX_ITERATIONS`, `TASK_EVAL_NO_WORKING_COPY`, `TASK_EVAL_LABEL`, `TASK_EVAL_OUT`.
Round 4 adds `TASK_EVAL_SET=long`, `TASK_EVAL_LONG=<mode>` (with
`TASK_EVAL_TASK_CALLS`, `_MINUTES` and `_USD`) and `TASK_EVAL_CONTINUES`.

---

## M0 — baseline (2026-09-27)

`deepseek/deepseek-v4-flash`, `max_iterations` 8, no working copy, 8 tasks × 2 trials.

| task | pass |
|---|---|
| create_file | 2/2 |
| two_edits_one_file | 2/2 |
| add_function_with_test | 1/2 |
| fix_failing_test | 0/2 |
| rename_across_files | 0/2 † |
| edge_case_bug | 0/2 |
| feature_from_spec | 0/2 |
| needs_iteration | 0/2 |
| **total** | **5/16 (31%)** |

Median 8 model calls, 35.8k tokens, 198 s per trial. **10 of 16 trials were stopped by
the model-call budget**, and **9 of the 11 failures proposed no edit at all**: the agent
spent all eight calls reading files and running commands, and the turn ended before it
changed anything. The first bottleneck is not edit quality; it is getting to an edit.

† Trial 1 of `rename_across_files` was failed by a **grader bug**, not the agent: the
check for leftover `CalcTotal` read the backup of the original file in `.mochiii/`.
Fixed in `7112301`; the fixture test now applies solutions through the edit path, which
would have caught it. That task is re-run for the baseline below.

---

## Decision rules — written before the runs they judge

**M1 (working copy).** Two arms, same tasks and trials:

- **A** — working copy, production budget (`max_iterations` 8).
- **B** — working copy, `max_iterations` 16.

The working copy stays **on by default** if A's task success is **≥ the baseline's**. If A
is *below* the baseline, it is switched off by default and the result is written here.
The per-turn budget for working-copy turns is raised to 16 **only if** B beats A by at
least 3 trials **and** B's median tokens are within 2× A's; otherwise it stays at 8, and
the budget question moves to the prompting that decides when the agent edits.

A tie at materially higher cost counts as a loss.

---

## M1 — the working copy (2026-09-27)

| arm | pass | median tokens | median calls | budget stops |
|---|---|---|---|---|
| M0 baseline (no working copy, 8 calls) | 5/16 (31%) | 35.8k | 8 | 10 |
| **A** — working copy, 8 calls | **6/16 (38%)** | 36.3k | 8 | 12 |
| **B** — working copy, 16 calls | **11/16 (69%)** | 44.9k | 8 | 6 |

The baseline's `rename_across_files` was re-run after the grader fix: still 0/2 (one trial
missed `cart_test.go`, one ran out of budget), so the baseline stands at 5/16.

**Decisions, by the rules above.** A ≥ baseline, so the working copy **stays on by
default**. B beats A by 5 trials at 1.24× the median tokens, so `models.agent.json`'s
`max_iterations` goes **8 → 16**. The median trial still makes 8 calls — the extra budget
is spent by the trials that need it, which is the shape a budget increase should have.

Per task, B vs baseline: fix_failing_test 2/2 (was 0/2), edge_case_bug 2/2 (0/2),
needs_iteration 1/2 (0/2) — the three tasks that need the test run against the change,
which only the working copy makes possible. feature_from_spec is 0/2 in every arm.

**What the traces show** (failing trials now log every call with its arguments). The agent
re-reads files it already has — the same file three times in one turn, `repo_map` twice —
and calls `sandbox_exec` as if it were a shell (`cat -n units/units.go && echo …`), which is
refused and costs a call. Two changes follow, measured next:

- **`sandbox_exec` says it is not a shell** — its argument was described as "the shell
  command to execute". Now it names the four programs it runs and says to use `read_file`.
- **The act nudge** (`daemon/actnudge.go`) — once, at half the turn's calls, a turn that
  was asked for a change and has neither edited nor run anything is told so, and told that
  what it read is already in front of it. Never in plan or check mode, never on a question.

## M1b — decision rule, written before the run

Arm **C**: working copy, 16 calls, the nudge and the `sandbox_exec` wording. Compared with
**B** (11/16, 44.9k median tokens). The **nudge stays only if C > B, or C = B at lower
median tokens**; otherwise it is removed. The `sandbox_exec` wording stays either way: its
old description was false.

**Result: C = 10/16 (45.8k median tokens) against B = 11/16 (44.9k). The nudge is
removed**, as the rule says. Within noise it did nothing measurable — and the traces show
one reason: it counted *running a command* as having acted, so a turn that ran `go test`
early and then re-read the same file four times without editing was never nudged. The
`sandbox_exec` wording stays.

## The model — the biggest lever (2026-09-27)

Same configuration as arm C (working copy, 16 calls), only the tier changed:

| tier | pass | median calls | median tokens | median seconds | ≈ $ / trial |
|---|---|---|---|---|---|
| `primary` — deepseek-v4-flash (arm C) | 10/16 (62%) | 8 | 45.8k | 297 | 0.003 |
| **`deepseek_v4_pro`** | **14/16 (88%)** | **4** | **17.6k** | **40** | **0.007** |
| `gemini_36_flash` | 14/16 (88%) | 9 | 31.3k | 25 | 0.03 |

Prices from OpenRouter's public model list on the day (flash $0.047/M in, v4-pro $0.348/M,
gemini $0.75/M). **`deepseek_v4_pro` passes 88% at a quarter of flash's calls and 7× the
speed, for about two and a half times the cost per task** — and about a quarter of
gemini's. Changing the default tier is a cost decision, so it is left to the owner.

`gemini_36_flash`'s two failures were one bug, since fixed (`c1abc3d`): it made a change
with `propose_edit`, then restated it as a SEARCH/REPLACE block in its answer, and the turn
offered both, so the function was added twice. Answer-text edits now go into the working
copy first, and a restatement of an edit already made is dropped. `deepseek_v4_pro`'s two
failures were turns that ended after 0–2 model calls with no edit; not yet explained.

## M3 — the spec arms (4 tasks with a `spec.md` × 2 trials)

| arm | pass | median tokens | median seconds |
|---|---|---|---|
| anchored — an ordinary turn (8 calls), spec active | 1/8 | 40.8k | 168 |
| build — `/spec build` (24 calls), spec active | 1/8 | 104.1k | 640 |
| *for reference:* M1 B on the same four tasks (16 calls, no spec) | 4/8 | — | — |

**Not earned, on this model.** `/spec build` ties the anchored turn at 2.5× the tokens, and
does worse than an ordinary 16-call turn with no spec at all. It stays what it already
was — an explicit, opt-in command — and is not recommended over a plain request yet.

**Why** — the traces are unambiguous, and it is not the build's own ceremony:
`update_tasks` took 1–4 calls a trial and `record_criterion` was never reached. What took
the budget was `read_file`: **10 to 18 reads per trial on projects of three or four
files**, the same files again and again. With `deepseek-v4-flash` on the price-sorted
zero-data-retention route, each model call took 25–50 s, so six of eight builds hit the
10-minute turn deadline before finishing. A longer, more structured turn gives a model
that re-reads more room to re-read.

The loop does not drop earlier tool results — everything read stays in the conversation
(checked: nothing trims them) — so the re-reading is the model's. That makes the model the
next variable: see the tier arms below.

---

## Decision rules for the next runs — written before them (all on `deepseek_v4_pro`)

The flash runs above were limited by the model; these repeat the open questions on the tier
that passes 88%, at the current code (no nudge, answer-text edits absorbed).

**M4 — the Planner that can look.** Arms: single agent, `researcher,coder` (what a bare
`/team` runs), `planner,coder`. `planner,coder` becomes what a bare `/team` runs **only if**
it passes strictly more trials than `researcher,coder` at no more than 1.5× its median
tokens. `/team` itself earns a recommendation over the single agent only if its better
shape passes strictly more trials than the single agent.

**M3 again — `/spec build`.** Arms: anchored (an ordinary turn with the spec active) and
build. `/spec build` is recommended over an ordinary turn with a spec **only if** it passes
strictly more trials at no more than 2.5× the median tokens; otherwise it stays opt-in and
unrecommended, as now.

### Result: VOID — the key's spending limit ran out mid-run

All five runs above stopped part-way: the provider began refusing every request with HTTP 403
"Key limit exceeded (total limit)". The key used for these evals has a **$1.00 total
limit**, and this day's runs spent it ($1.02). The trials that completed before that —
single 2/2, researcher→coder 1/1, planner→coder 2/2, build 0/3, anchored 0/0 — are far too
few to decide anything, so **no decision is taken: `/team` stays researcher→coder and
`/spec build` stays opt-in and unrecommended**, exactly as before. The rules above stand
for when the runs can be repeated.

Two product bugs came out of it, both fixed:

- the 403 read as "the configured API credentials were rejected — check the API key",
  sending the user to replace a key that was valid, only spent (`54b69c1`: it is now "your
  credit or spending limit is used up", and not retried);
- a provider reply with no text and no tool call ended the turn silently — the two
  unexplained `deepseek_v4_pro` failures above were exactly this (`b861b89`: asked once
  more; twice empty is reported as incomplete).

---

## Round 2 — which model is the default (rules written 2026-09-27, before the runs)

**Why a second round.** The owner prefers `deepseek-v4-flash` because it is cheap, and wants
`deepseek-v4-pro` as the default only if it is *really needed*. The eight tasks above cannot
say: both strong models are at or near their ceiling. Pro's two failures there were
empty replies, which are now retried (`b861b89`). Gemini's two failures were the
double-applied edit, now fixed (`c1abc3d`).

**What changed in the harness:**

- **Six harder tasks**, each proved by `TestTaskFixturesAreValid`. On the untouched
  project the hidden tests fail *on their own*, not only a side check. On the reference
  solution, applied through the edit path, everything passes.

  | task | what it asks |
  |---|---|
  | `bug_hunt_medium` | a 23-file shop library; the prompt gives only the symptom (a coupon ignored when typed in capitals); the cause is two packages away from where it shows |
  | `signature_change` | add a `ctx` parameter to `store.Get` and pass it through 8 call sites in 4 packages |
  | `multi_package_feature` | a priority field through model → file store → handler, with ordering and validation (has a `spec.md`) |
  | `semver_from_spec` | semantic-version comparison from a written spec: pre-release ordering, build metadata, numbers wider than 64 bits, 16 invalid forms (has a `spec.md`) |
  | `refactor_keep_behaviour` | pull three copies of table layout into one function; output byte-identical; the hidden test parses the code to check the copies are gone |
  | `npm_no_deps` | RFC 4180 quoted fields in a Node project, graded by `npm test` in the sandbox |

- **Cost is the provider's bill.** Each call's usage chunk gives its dollar cost, cached
  tokens, reasoning tokens and serving provider. On OpenRouter, the key's total usage is
  also read before and after each run. A race that could drop a trial's last call from
  the count is fixed, with a test that fails without the fix.
- **Per-tier settings, as the product sends them.** `reasoning_effort` and `provider_sort`
  on a tier in `models.json`, and `TASK_EVAL_REASONING` / `TASK_EVAL_PROVIDER_SORT` for a
  run.

**Budget:** $3.00 in total for Stages A–D, approved by the owner. Before each run the
key's remaining limit is checked. A run does not start unless its estimate plus a $0.50
reserve for the owner's own use fits.

**Stage A — what makes flash better** (14 tasks × 2 trials each):

- **F0** flash as it ships;
- **F-think** flash with `reasoning_effort: medium`;
- **F-fast** flash with `provider_sort: throughput`;
- **P** pro as it ships.

A setting joins **flash-best** if either:

- its arm passes strictly more trials than F0, at no more than 2× F0's measured cost per trial; or
- for F-fast only: it passes at least as many as F0, with median seconds at most half of
  F0's, at no more than 2× the cost.

If flash-best is a combination that has not been run, it is run fresh.

**Stage B — the default** (flash-best and P, taken to 4 trials per task, 56 each):

- **Pro becomes the default** if any one of these holds:
  - it passes **≥ 5 more trials of 56** than flash-best (about 9 points);
  - on some task, pro passes **≥ 3 of 4** where flash-best passes **≤ 1 of 4** (a class of
    task flash cannot do);
  - the two pass rates are within noise, but flash-best's median seconds are **more than
    3×** pro's (the owner's rule: cost first, but not at any speed).
- **Otherwise flash-best stays the default**, with its winning settings on the `primary` tier.

Cost per solved task and median seconds are reported either way.

**Stages C and D** repeat the M4 (`/team` shape) and M3 (`/spec build`) rules written
above, unchanged, on whichever model is the default after Stage B.

### Status: not yet run (2026-09-27)

Everything the runs need is built and committed:

- the six new tasks;
- cost read from the provider's bill;
- the per-tier settings;
- the rules above.

None of the runs has started. The key they would spend had used up its $1.00 limit
earlier the same day. Later that day it stopped authenticating (HTTP 401 from the key
endpoint). The runs start when a funded key is connected, within the $3.00 cap, in
stage order.

**Until then nothing changes:**

- the default stays `primary` (deepseek-v4-flash);
- `/team` stays researcher → coder;
- `/spec build` stays opt-in.

### Amendment before Stage B (2026-09-28)

The owner connected a new key and raised its limit to $3.00. Eval spending stops at
**$2.50**, keeping $0.50 for the owner's own use.

**What Stage A's pro arm showed.** It passed 21 of 28 trials for $0.47. Five of its
seven failures had nothing to do with the task:

- **The failure:** the turn ended after 2–3 calls on an empty reply, twice in a row.
- **The captured streams** (`TASK_EVAL_DUMP_EMPTY`) show the model deciding to call a
  tool. The bill counts 48–113 output tokens past its thinking.
- **The host,** DigitalOcean, delivered neither the call nor any text, and the retry
  went back to it.

`dc77b85` fixes this: the retry and the rest of the turn avoid the host that sent the
empty reply. No flash trial was served by that host.

**So Stage B runs both finalists fresh, 56 trials each (4 per task), on the fixed
code,** instead of adding 28 trials to Stage A's. Otherwise pro's number would mix
two versions of the loop. The rules above are unchanged. Stage A's numbers stay
reported as they are.

**Budget consequence:** Stage B costs about $1.20 of what is left. Stages C and D
run only if the remainder covers them; they are not squeezed into a smaller,
undecidable form.

### Stage A result (14 tasks × 2 trials, run in parallel, 2026-09-28)

| arm | pass | median s | median calls | $ / trial (billed) | budget stops |
|---|---|---|---|---|---|
| **P** — pro as shipped | **21/28 (75%)** | **46** | 6 | 0.0169 | 5 (all empty replies — see the amendment) |
| F0 — flash as shipped | 9/28 (32%) | 342 | 11 | 0.0049 | 16 |
| F-think — flash, `reasoning_effort: medium` | 10/28 (36%) | 412 | 11 | 0.0066 | 17 |
| F-fast — flash, `provider_sort: throughput` | 8/28 (29%) | 384 | 13 | 0.0060 | 18 |

**By the rule:**

- **F-think joins flash-best.** It passes strictly more than F0, 10 against 9, at 1.35×
  F0's cost, within the 2× limit. The margin is one trial, which is noise, but the rule was
  written first and it decides.
- **F-fast does not join.** It passes fewer trials than F0, and the faster host did not make
  the turn faster: it made more calls and took longer.

Flash-best is therefore flash with `reasoning_effort: medium`.

**What the flash trials show.** Flash's failures are the ones measured in round 1:

- a turn spends its 16 calls reading and running, and never edits (16–18 budget stops per
  arm);
- five of the six harder tasks are 0/2 in every flash arm.

Pro fails `bug_hunt_medium` too. It passes `semver_from_spec`, `signature_change` and
`refactor_keep_behaviour`.

### Stage B result: **pro becomes the default** (2026-09-28)

Both finalists ran on the fixed loop, 4 trials per task.

| task | pro | flash-best |
|---|---|---|
| create_file | 4/4 | 4/4 |
| fix_failing_test | 4/4 | 3/4 |
| add_function_with_test | 3/4 | 2/4 |
| two_edits_one_file | 4/4 | 4/4 |
| rename_across_files | 4/4 | 2/4 |
| edge_case_bug | 4/4 | 1/3 |
| feature_from_spec | 4/4 | 0/2 |
| needs_iteration | 4/4 | 0/2 |
| npm_no_deps | 3/4 | 0/2 |
| bug_hunt_medium | 1/4 | 0/1 |
| signature_change | 4/4 | 0/1 |
| multi_package_feature | 4/4 | 0/2 |
| semver_from_spec | 3/4 | 0/1 |
| refactor_keep_behaviour | 4/4 | — |
| **total** | **50/56 (89%)** | **16/34, at most 38/56** |
| median seconds | ~51 | 234 |
| billed $ per trial | ~0.022 | ~0.004 |

**How pro's 56 trials ran.** Pro's run reached its dollar cap after 50 trials, one of
them a transport error. With the owner's approval, the 7 missing graded trials were run
separately, on the same code and tier, and merged: 3 of `semver_from_spec` (2 passed)
and 4 of `refactor_keep_behaviour` (4 passed). None of pro's Stage B trials ended on an
empty reply; that failure was 5 of 28 in Stage A, before `dc77b85`.

**How flash-best ran.** It ran one trial at a time, at 2–8 minutes a trial.

- **Split for speed.** After 20 trials, its 9 remaining tasks were split into parallel
  runs with the same settings and code.
- **One extra trial.** One `edge_case_bug` trial finished in the sequential run before it
  was stopped. Trials were counted in time order, 4 per task, which is a rule about
  order, not outcome.
- **Stopped early.** The runs were stopped once the rule's outcome could no longer
  change. At that point flash-best could reach at most 38/56, even by passing every
  remaining trial.

**By the rule,** two clauses each decide it:

- pro passes at least 12 more trials of 56, and the rule needs 5;
- flash-best's median is 4.6× pro's, over the owner's 3× limit.

**`default_tier` is now `deepseek_v4_pro`** in `models.json` and `models.agent.json`.
Flash stays selectable with `/model primary`, at about a fifth of the cost.

**Spend.** Round 2 cost $2.64 of the approved $3.00, all on the owner's key.

**Stages C and D (`/team` shape, `/spec build`) did not run.** The $0.37 left on the key
cannot cover them on the new default. Until they run:

- `/team` stays researcher → coder;
- `/spec build` stays opt-in and unrecommended.

Their rules above still stand.

### Stages C and D — amendment before they run (2026-09-28)

The owner raised the key's limit to $7.00 for these two stages. Hard cap: **$3.90**
across both, split into per-arm dollar caps. All arms run on the new default,
`deepseek_v4_pro`, in parallel.

**Stage C (`/team` shape, M4 rules unchanged)** runs 14 tasks × 2 trials each for
`researcher,coder` and `planner,coder`.

The single-agent arm is **not re-run**. It is Stage B's pro trials: the first two graded
trials of each task, in time order. That is the same code, model and harness, and the
choice depends only on order. It scored **23/28**, median 36.3k tokens. It was computed
and written here before either `/team` arm ran.

**Stage D (`/spec build`, M3 rules unchanged)** runs the 6 tasks that have a `spec.md`,
2 trials each, as two arms:

- **anchored:** an ordinary turn with the spec active;
- **build:** `/spec build`.

### Stage C result: bare `/team` stays `researcher → coder`, and `/team` is recommended by one trial (2026-09-28)

| task | single agent | researcher → coder | planner → coder |
|---|---|---|---|
| create_file | 2/2 | 2/2 | 2/2 |
| fix_failing_test | 2/2 | 2/2 | 1/2 |
| add_function_with_test | 1/2 | 2/2 | 2/2 |
| two_edits_one_file | 2/2 | 2/2 | 2/2 |
| rename_across_files | 2/2 | 2/2 | 2/2 |
| edge_case_bug | 2/2 | 2/2 | 2/2 |
| feature_from_spec | 2/2 | 2/2 | 1/2 |
| needs_iteration | 2/2 | 2/2 | 2/2 |
| npm_no_deps | 1/2 | 2/2 | 0/2 |
| bug_hunt_medium | 0/2 | 0/2 | 1/2 |
| signature_change | 2/2 | 2/2 | 2/2 |
| multi_package_feature | 2/2 | 2/2 | 2/2 |
| semver_from_spec | 1/2 | 1/2 | 2/2 |
| refactor_keep_behaviour | 2/2 | 1/2 | 1/2 |
| **total** | **23/28** | **24/28** | **22/28** |
| median tokens | 36.3k | 53.2k | 58.5k |
| median seconds | 63 | 148 | 122 |
| billed $ per solved task | 0.030 | 0.050 | 0.047 |
| trials that ran any command | 26/28 | **0/28** | **0/28** |

**By the rule:**

- **`planner,coder` does not replace `researcher,coder`.** It passes fewer trials, 22
  against 24. Its tokens are inside the limit (58.5k against 1.5 × 53.2k = 79.8k), but the
  rule needs both clauses. `teamPipeline` is unchanged.
- **`/team` earns the recommendation over the single agent.** Its better shape passes
  strictly more trials, 24 against 23. The margin is one trial, which is noise, as it was
  for F-think in Stage A, but the rule was written first and it decides. The price is 1.5×
  the tokens, 2.3× the median time and 1.7× the cost per solved task.

**What the failures show: the Coder cannot run anything.** `roleCoder`
([`daemon/roles.go`](../daemon/roles.go)) has read and edit tools and no `sandbox_exec`.
Only the Tester runs commands, and it reports rather than fixes.

- **No commands at all.** Neither `/team` arm ran a command in any of its 56 trials. The
  single agent ran one in 26 of 28.
- **`refactor_keep_behaviour`:** both `/team` failures are compile errors that `go build`
  shows: `formatTable redeclared`, and `undefined: formatTable`.
- **Planner → coder:** three failures (`npm_no_deps` ×2, `feature_from_spec`) end with the
  Coder saying it could not run the tests, then asserting that they pass.

**The other `/team` misses:**

- **`fix_failing_test` (planner → coder).** The Coder wrote its fix as a SEARCH/REPLACE
  block in its answer, not through `propose_edit`. The search text is the body of both
  `Max` and `Min`, so the edit was refused as ambiguous. That refusal is correct, and the
  turn was already over, so nothing asked again.
- **`semver_from_spec` (researcher → coder).** The trial hit the call limit before writing
  the test the task asked for.
- **`bug_hunt_medium`** is the hardest task. It fails in every arm, except one planner →
  coder trial.

**The next candidate, not built:** give the Coder `sandbox_exec`, confined and approved as
for the single agent. Under this harness it becomes what `/team` runs only if it passes
strictly more trials than today's `researcher → coder`.

### Stage D result: `/spec build` stays opt-in and unrecommended (2026-09-28)

| task (has a `spec.md`) | anchored (spec active) | `/spec build` |
|---|---|---|
| add_function_with_test | 2/2 | 2/2 |
| edge_case_bug | 2/2 | 2/2 |
| feature_from_spec | 2/2 | **0/2** |
| needs_iteration | 2/2 | 2/2 |
| multi_package_feature | 2/2 | 2/2 |
| semver_from_spec | 2/2 | 2/2 |
| **total** | **12/12** | **10/12** |
| median tokens | 46.3k | 68.2k |
| median seconds | 96 | 132 |
| billed $ per solved task | 0.036 | 0.064 |

**By the rule:** build passes fewer trials than anchored, 10 against 12. Its tokens are
inside the limit (68.2k against 2.5 × 46.3k = 115.8k), but the rule needs both clauses.
`/spec build` stays opt-in, and an ordinary turn with the spec active remains the
recommendation.

**Both misses are `feature_from_spec`:**

- **Trial 1.** It implemented `Slugify("Version 2.0")` as `"version-2-0"`, where the spec
  says `"version-20"`. Its own tests did not cover that case.
- **Trial 2 ended one step early.** It wrote the tests, ran them, and replied: "tests
  compile but fail because `Slugify` doesn't exist yet. Now I'll implement it." That reply
  had no tool call, so the turn ended, with "implement" still open on its own
  `update_tasks` list. A reply with no tool call ends a turn in build mode, as everywhere.

**A gap, not built:** build mode could send such a reply back once while `update_tasks` has
open items. It would not change this verdict: had trial 2 passed, build would be 11/12
against 12/12.

### How Stages C and D ran

- **Setup.** All four arms ran in parallel on `deepseek_v4_pro` at `2c88cfe`, 2 trials
  per task.
- **The laptop slept three times** during the runs: 10:13–10:48, 11:22–11:53, and
  11:57–17:54 (the last was a lid close).
  - Go's timers run on the monotonic clock, which stops while suspended, so the recorded
    seconds leave the sleeps out.
  - The two Stage C trials in flight across a sleep resumed and passed.
  - No trial in any arm ended on a transport error.
- **Budget stops:** 2 in each Stage C arm and 1 in each Stage D arm. All were the per-turn
  call limit, not time. Three of the six trials still passed.
- **Spend.**
  - **Per-call bills:** $3.29 in all:

    | arm | billed |
    |---|---|
    | researcher → coder | $1.19 |
    | planner → coder | $1.03 |
    | anchored | $0.44 |
    | build | $0.64 |

  - **The key:** usage rose $3.35 (from $2.71 to $6.06), inside the $3.90 cap. That is
    $0.06 more than the bills add up to. The key's figure is the ground truth.
  - **Per-arm caps** are checked before each trial, so an arm can pass its cap by one
    trial. Anchored did, $0.44 against $0.40.
- **Round 2 in all:** $2.64 (Stages A and B) + $3.35 = **$5.99**, all on the owner's key.

The raw summaries are the four `R2 Stage C` / `R2 Stage D` lines in
[`agent_workflow_eval.jsonl`](agent_workflow_eval.jsonl).

## Round 3 — the `/team` phases share their opening (rules written 2026-09-30, before the run)

**What changes.**

- **The same opening in every phase:** the same system message (the base prompt plus one
  paragraph about the pipeline), the same tool list (every tool any phase may use), and
  the same history.
  - Each phase's own instructions open its own message, in a `<step_role>` block.
  - The user's words are fenced in `<user_request>`.
  - Earlier phases' findings follow, as reference, defused like other untrusted text.
  - What a phase may *call* is still its own role's list, refused at dispatch.
- **The first empty reply goes back to the same host,** with a one-line note. Only a
  second empty reply in a row moves the turn to another host; a third ends it.

**Why.**

- **Before** (2 trials at `55cc8d7`, $0.05 on the key): the Coder's first call on
  DigitalOcean got 1,280 of 3,582 prompt tokens from the cache, the base prompt only.
  Every later Coder call got 3,300–4,900.
- **One empty reply was captured** and its exact request replayed to DigitalOcean four
  times. Three came back as ordinary tool calls, one empty again (73 output tokens billed,
  nothing delivered). The drop is intermittent, so leaving the host at the first one threw
  its cache away for nothing.

**The arm:**

- `researcher,coder` on `deepseek_v4_pro`, 14 tasks × 2 trials, as Stage C;
- two shards in parallel, `TASK_EVAL_MAX_USD` 0.65 each ($1.30 in all);
- empty replies dumped.

**Rules.**

- **Quality:** the change stays at **23/28 or more**, the single agent's Stage C score.
  Stage C's `researcher,coder` passed 24/28, and one trial either way is noise. At
  **22/28 or fewer**, the phase layout is reverted.
- **Mechanism:** over trials whose Coder opened on DigitalOcean, the median cached share of
  its first call must be above the before-arm's 36% (1,280 of 3,582). Otherwise the layout
  is reverted even if quality holds: it would carry the risk for nothing.
- **Waste:** refused calls to a tool outside a phase's role are reported. They are what
  offering every phase the pipeline's tools can cost.
- **Cost per trial** is reported against Stage C's $0.0425 as context only. Other changes
  since then also cut cost: each step now echoes only its own words, and a stuck loop stops.
- **The same-host retry** stays unless a trial ends on three empty replies in a row.

### Round 3 result: the shared opening stays, and so does the same-host retry (2026-09-30)

Run at `5d19d3a` as ruled above: $1.00 billed per the usage chunks. The key moved $0.9986,
read before and after both shards. Each shard's own "key delta" in the JSONL includes the
other shard, because they ran at the same time.

| task | Stage C researcher → coder | Round 3 |
|---|---|---|
| create_file | 2/2 | 2/2 |
| fix_failing_test | 2/2 | 2/2 |
| add_function_with_test | 2/2 | 2/2 |
| two_edits_one_file | 2/2 | 2/2 |
| rename_across_files | 2/2 | 2/2 |
| edge_case_bug | 2/2 | 2/2 |
| feature_from_spec | 2/2 | 2/2 |
| needs_iteration | 2/2 | 2/2 |
| npm_no_deps | 2/2 | 2/2 |
| bug_hunt_medium | 0/2 | 1/2 |
| signature_change | 2/2 | 2/2 |
| multi_package_feature | 2/2 | 2/2 |
| semver_from_spec | 1/2 | 1/2 |
| refactor_keep_behaviour | 1/2 | 2/2 |
| **total** | **24/28** | **26/28** |
| median tokens | 53.2k | 56.1k |
| median seconds | 148 | 131 |
| billed $ per trial | 0.0425 | 0.0357 |
| billed $ per solved task | 0.050 | 0.038 |
| Coder's first call cached on DigitalOcean (median) | 36% (before arm, 1 trial) | **77%** (26 trials) |

**By the rules:**

- **Quality holds: 26/28,** above the keep line of 23/28. The two misses:
  - **`bug_hunt_medium` trial 1.** The Coder fixed the coupon bug but left the invoice test
    failing. It said it could not run the tests: the Coder still has no `sandbox_exec`, and
    no trial ran a command. Trial 2 passed; Stage C's `researcher → coder` failed both.
  - **`semver_from_spec` trial 2** ended in a transport error, counted here as a failure.
    See "One stream cut" below.
- **The mechanism works.** The median cached share of the Coder's first call on
  DigitalOcean was 77% across 26 trials (range 58–96%), against 36% before. 25 of the 26
  cached exactly 3,072 tokens: the shared system message and tool list, in whole 256-token
  blocks.
  - **One caveat.** The before figure came from the first trial of its run, when nothing was
    cached yet. Most Round 3 trials ran right after another trial, and the cache carries
    across trials: the Researcher's first call was a median 92% cached. The old layout would
    have had some of that warmth too.
  - **The cold start is the clean comparison, and it holds.** Shard B's first trial was
    `fix_failing_test`, the same task and position as the before arm's first trial, and its
    Researcher's first call found only 256 tokens cached.
    - Before, that Coder opened at 1,280 of 3,582.
    - Now it opened at 3,072 of 3,826, reusing what its own Researcher had cached seconds
      earlier.
    - A user's `/team` question usually starts cold, so this is the case that matters.
  - Over all calls, 73.4% of tokens were cached, against 67.2% in Stage C.
- **Waste: 3 refused calls in 28 trials,** all by the Coder, in two trials that both passed.
  - The Researcher's tools are a subset of the Coder's, so the Coder's menu is unchanged.
    These calls named a tool that was in no phase's list.
  - The Researcher is the only phase now offered more than before, and it made no refused
    calls.
  - A refused call is not in the trial's tool list, so the eval has the count but not the
    tool's name.
- **Cost: $0.0357 per trial,** against Stage C's $0.0425 (−16%), for about the same tokens.
  This is context only: other changes since Stage C also cut cost.
- **The same-host retry stays.** DigitalOcean sent 25 empty replies. Each was reasoning that
  ended with `finish_reason: stop` and no text or tool call.
  - After the 19 first empties, OpenRouter sent 18 retries back to DigitalOcean and 1 to
    SiliconFlow. 12 of those 18 succeeded, keeping the host and its cache.
  - The other 6 were empty again and moved on, and all 6 succeeded elsewhere.
  - No trial saw three in a row. 12 of 28 trials still used more than one host.

**One stream cut, not changed here.**

- **What happened.** `semver_from_spec` trial 2's Coder reasoned for five minutes without
  answering: 39,046 characters, mostly test cases. The daemon's own per-request limit
  (`requestTimeout`, 5 minutes, [`daemon/provider.go`](../daemon/provider.go)) cut the stream
  at exactly 300 s, measured from the first chunk to the dump.
- **Why it was not retried.** The attempt alone had used up the 45 s retry budget, and only
  a silent stall gets a retry past it. So the turn ended with "provider unreachable".
- **A candidate for a later round.** Give a request that reaches the 5-minute limit, after
  long reasoning and no answer, the one retry a stall gets. It is a new behaviour, so it
  needs its own measurement.

---

## Round 4 — long tasks against a patient user (rules written 2026-10-01, before the run)

**What is measured.** Long tasks (`/debug`, `/fix`, `/refactor` and `/task`, built in
`9547bcd`–`194f265`) are compared with today's single agent. The question is whether they
get more multi-step jobs done than the single agent with a patient user typing "continue",
and at what price.

**The tasks** (`TASK_EVAL_SET=long`): five new fixtures plus `bug_hunt_medium`, the hardest
of Round 2.

| task | what it takes | reference fix | mode in arm B |
|---|---|---|---|
| `multi_bug_hunt` | three unrelated bugs in three packages; the existing tests pass, so they do not show them | 3 files | `debug` |
| `regression_from_history` | a boundary the last commit broke, in a real two-commit git history (`prepare.sh` builds it) | 1 line | `debug` |
| `shared_root_cause` | five failing tests in five packages, one cause in a sixth, and a comment that invites a wrong fix | 1 file | `fix` |
| `bug_hunt_medium` | a coupon honoured in one checkout path and not another | 1 file | `fix` |
| `cross_package_refactor` | a type renamed, and a function replaced by one that takes a context, across six packages | 9 files, 19 hunks | `refactor` |
| `feature_many_edits` | a currency threaded through four packages, with a new error and changed signatures | 7 files, 18 hunks | `task` |

- **Every fixture passes the validity contract** of `TestTaskFixturesAreValid` (no model,
  no key):
  - the untouched project fails;
  - the hidden tests fail on their own;
  - the reference solution, applied through the real edit path, passes.
- **Each arm-B mode is the one a user would pick from the task's words,** chosen before the
  run:
  - `debug` where the cause has to be found from symptoms or history;
  - `fix` where the report hands over a failing case;
  - `refactor` and `task` for the refactor and the feature.
- **`hunt` is not measured.** It produces findings, and no fixture grades findings.

**The arms.**

- **Common setup.** Both arms run on `deepseek_v4_pro` with the shipped
  `models.agent.json`, and `search_code` off as in every round (a fixture has no index).
  2 trials per task, so 12 per arm.
- **A: the single agent and a patient user** (`TASK_EVAL_CONTINUES=5`).
  - Each turn is an ordinary turn. The eval accepts its edits, then types "continue", up to
    5 times, while the turn was cut short by a limit or the project's own tests fail.
  - It never looks at the hidden tests. Each new turn carries the conversation as text, as
    the product does.
- **B: a long task** (`TASK_EVAL_LONG=<mode>`). One request on the shipped task budget:
  - 30 minutes, $0.50 and 150 model calls;
  - segments of 20 calls;
  - commands time out at 300 s instead of 30;
  - the finish gate needs a passing test run after the last edit.
- **Both arms are graded the same way.** Every edit a trial ends with is applied, as a user
  pressing `y`, then the hidden tests run.
- **What differs is the product.** B gets the long-task menu (`grep`, `git_history`,
  `checkpoint`, `investigate`, `rename_symbol`, ranged reads), A the ordinary one. That
  difference is what is being compared.

**Rules.**

- **B is recommended** only if it passes **strictly more** trials than A, at **no more than
  1.5×** A's billed $ per solved task. A lead of one trial meets the rule, and is reported
  as within noise.
- **`/debug`, `/fix` and `/refactor` stay long tasks whatever the result.** They are the
  commands for a complete task, by the owner's decision (see the amendment below). Round 4
  decides what may be claimed for them, not whether they stay.
- **If B is recommended,** the README says so, with the numbers.
- **If B is not recommended,** the README says plainly that long tasks have not yet been
  shown to beat continuing by hand. Every task B lost is diagnosed from its saved ledger,
  and the cause is fixed before the round runs again.
- **Defects, whatever the totals.** Each of these is fixed before any recommendation. The
  round's numbers stand as measured.
  - A B trial billed more than its $0.50 budget plus one call: the budget check failed.
  - A B trial that ended `stuck` or `blocked` while its ledger shows the work going right:
    the stuck rule or the finish gate stopped a trial it should not have.
- **Reported, not ruled:**
  - the pass count per task;
  - median calls, seconds and $;
  - the turns A used;
  - B's segments and how its trials ended (`finished`, `budget`, `stuck`, `blocked`);
  - the B trials that ended `finished` with the hidden tests failing. This shows what the
    gate's passing run is worth.
- **VOID:** an arm that stops on its $ cap before all 12 trials, or more than 10% transport
  errors (the harness's own rule). A void round decides nothing.

**Spend.**

- **Expected:** about $4–8.
- **Caps:**
  - `TASK_EVAL_MAX_USD` 2.50 for each of A's two shards.
  - For B, $0.50 per trial in each shard. Only a broken budget check can reach that.
  - That is $11 at most, plus one trial's overshoot per shard. The cap is checked before
    each trial starts.
- **Before the run,** check the key's `limit_remaining`.

**How to run.** Six shards run in parallel, with `MOCHIII_API_BASE` and `MOCHIII_API_KEY`
set as above. Keep the machine awake: a closed lid suspends the shards.

```
export PATH=$HOME/.local/go/bin:$PATH
run() { env TASK_EVAL_SET=long TASK_EVAL_TRIALS=2 TASK_EVAL_OUT=$PWD/docs/agent_workflow_eval.jsonl "$@" \
  go test -tags eval -count=1 -run 'TestTaskSuccess$' -v -timeout 480m ./daemon; }
# A
run TASK_EVAL_CONTINUES=5 TASK_EVAL_MAX_USD=2.50 TASK_EVAL_LABEL=r4-A1 \
  TASK_EVAL_ONLY=multi_bug_hunt,regression_from_history,shared_root_cause
run TASK_EVAL_CONTINUES=5 TASK_EVAL_MAX_USD=2.50 TASK_EVAL_LABEL=r4-A2 \
  TASK_EVAL_ONLY=bug_hunt_medium,cross_package_refactor,feature_many_edits
# B
run TASK_EVAL_LONG=debug    TASK_EVAL_MAX_USD=2.00 TASK_EVAL_LABEL=r4-B-debug \
  TASK_EVAL_ONLY=multi_bug_hunt,regression_from_history
run TASK_EVAL_LONG=fix      TASK_EVAL_MAX_USD=2.00 TASK_EVAL_LABEL=r4-B-fix \
  TASK_EVAL_ONLY=shared_root_cause,bug_hunt_medium
run TASK_EVAL_LONG=refactor TASK_EVAL_MAX_USD=1.00 TASK_EVAL_LABEL=r4-B-refactor \
  TASK_EVAL_ONLY=cross_package_refactor
run TASK_EVAL_LONG=task     TASK_EVAL_MAX_USD=1.00 TASK_EVAL_LABEL=r4-B-task \
  TASK_EVAL_ONLY=feature_many_edits
```

**Dry run (no key, no spend).** Both arms ran on `regression_from_history` against a
scripted loopback model.

- **B** read the file, edited it, ran a real `go test ./...` in the sandbox, and called
  `finish_task`, which the gate accepted; its summary is the reply. That is 4 calls, it
  ended `finished`, and it passed. It took 5 calls until the call that asked for the
  summary a second time was removed (2026-10-01, before any paid run).
- **A** had its turn cut to 2 calls. The eval typed "continue" once, and turn 2 fixed the
  bug: 2 turns, and it passed.
- **The dry run caught one defect before any spend.** The refactor check (no old names
  left) counted the backups under `.mochiii/` and failed the reference solution. It now uses
  `noGoFileContains`'s walk, which skips them; the M0 baseline had learned this once
  already.

This proves the harness works, not that a model can do the tasks.

### Amendment before the run (2026-10-01)

The owner decided that `/debug`, `/fix` and `/refactor` are long-task commands by design:
each is for a complete task, worked through to a verified finish.

- **Withdrawn:** as first written, a loss in Round 4 would have turned these three back
  into one-line hints on an ordinary turn.
- **Unchanged:** the comparison, the recommendation rule, the defect rules, the arms and
  the caps.
- **What a loss now does:** it limits what the README may claim, and starts a diagnosis
  instead of a revert.

### Status: not yet run (2026-10-01)

The key has $0.74 left of its $8 limit, and the run needs about $4–8.

### Amendment before the run (2026-10-04): what $7.72 buys

Written before any paid call of this campaign. The key had $7.72 left, shared
with the owner's daily use, so about $0.75 stays untouched and the rest is spent
in order of value per dollar.

1. **Reliability checks, about $0.50 together, run one at a time** with the
   key read before and after each: `TestToolCallReliability`,
   `TestToolMenuSizeCurve`, `TestAgentLoopReliability`, `TestOrchestrationLive`.
   Each judged by its own gates, as written in its file.
2. **Single-agent regression: the 14 Round-2 tasks x 2 trials** on
   `deepseek_v4_pro`, `TASK_EVAL_MAX_USD=0.90`. Stage B measured 50/56 (89%),
   which predicts 25/28. **A regression is flagged if 21/28 or fewer pass,**
   and every failing trial is diagnosed from its saved log.
3. **Round 4 at 1 trial per task per arm, not 2** -- 6 trials per arm. Arm A
   in one shard capped at $1.20; arm B with $0.50 per trial in each shard, the
   long task's own budget, so only a broken budget check reaches a cap. The
   rules, arms and defect checks are unchanged. With 6 trials per arm a lead of
   one or two is within noise and is reported that way; an arm that stops on
   its cap before 6 trials is VOID.
4. **`/team` is not re-run** unless money is left after step 3: it measured
   26/28 on 2026-09-30, and its orchestration code has not changed since.

### Results (2026-10-04)

All on the tree at `e607d24` and the shipped configs, billed from the owner's key
(which was read before and after each step).

**1. Reliability checks.**

| check | model | result | billed |
|---|---|---|---|
| `TestToolCallReliability`, 84 trials | deepseek-v4-flash | 4 of 4 gates pass: well-formed 100%, schema-valid 98.6%, right tool 98.6%, clean finish 98.8% | $0.003 |
| `TestToolMenuSizeCurve`, 105 calls | deepseek-v4-flash | 94.3% at 5 tools, 91.4% at 8, 97.1% at 12 | $0.004 |
| `TestAgentLoopReliability`, 30 turns | deepseek-v4-flash | **4 of 4 gates fail**: terminates 90.0% (95), no repeated call 76.7% (95), uses tool output 88.5% (90), within four iterations 76.7% (80) | about $0.10 |
| `TestAgentLoopReliability`, 30 turns | deepseek-v4-pro | **4 of 4 gates pass**: terminates 100%, no repeated call 100%, uses tool output 100%, within four iterations 90.0% | $0.06 |
| `TestOrchestrationLive`, 3 scenarios | deepseek-v4-flash (`models.json`) | Both real questions answered from the code they ask about and streamed to the user; partial work streamed when the budget stopped a turn; the Researcher wrote nothing. The Planner gate assumed an empty tool list, stale since `8fd3309` gave it read tools; corrected to "reads only" (`dfd1d7f`) it passes in all three, re-scored from the run's log | $0.04 |

The loop check reads `models.json`, whose primary tier is flash, so it measures
flash running the agent loop: a model a user only gets in agent mode by choosing
it, since agent mode has defaulted to `deepseek_v4_pro` since 2026-09-28. On
2026-07-31 the same check passed all four gates on the same model. Five of the 30
turns repeated an identical call and three ran out of steps while exploring; the
built-in tool set has grown a great deal since July, which that report names as
the reason to re-measure. **On pro -- agent mode's default -- the same 30 turns
pass all four gates** (`LOOP_EVAL_MODEL=deepseek/deepseek-v4-pro`): terminates
100%, no repeated call 100%, uses tool output 100%, within four iterations 90%,
with no repeated call stalled at all ($0.06). The loss is flash's, in today's
larger tool set; the default is unaffected.

**2. Single-agent regression, 14 tasks x 2 on `deepseek_v4_pro`: 26/28 (93%)**,
against 25/28 predicted from Stage B's 89%. No regression (the flag was 21 or
fewer). Both misses are `bug_hunt_medium`: the agent made coupon codes
case-insensitive and did not trim surrounding spaces, which the hidden test
types (`" SAVE10 "`, `"save10\t"`); the reference fix does both. A judgment miss,
on the task that was also the hardest in Round 2. Billed $0.42; median 6-9 calls
and 15-36 s per task.

**3. Round 4, one trial per task per arm.**

| arm | solved | billed | per solved task |
|---|---|---|---|
| A: single agent, up to 5 "continue"s | 4 of 6 | $0.13 | $0.033 |
| B: long tasks | 3 of 6 | $0.19 | $0.063 |

**B is not recommended:** the rule asks for strictly more passes. At six trials
an arm, a difference of one is within noise. No B trial came near its $0.50
budget (the dearest was $0.07).

**The defect rule fired.** Two B trials -- `/debug` on `multi_bug_hunt` and
`/refactor` on `cross_package_refactor` -- ended `stuck` after two model calls
and no tool call at all. Both replies were a sentence of intent ("I'll start by
understanding the project structure...") and nothing else, and two segments
without progress is the stuck rule. **Both trials were served entirely by the
DigitalOcean host** (2 of 2 calls each); every other B trial was served mostly or
entirely by Parasail, and none of the 28 single-agent trials reached
DigitalOcean. That is the Round 2 failure again -- a host that returns the text
before a tool call and drops the call. `dc77b85` retries an *empty* reply on
another host; these replies are not empty, so nothing retried them, and a long
task reads a text-only segment as unfinished work. By this round's rule the cause
is fixed before Round 4 runs again. Two fixes are on the table, and both are the
owner's call: exclude DigitalOcean for pro in `models.agent.json`'s provider
settings, or treat a long-task segment with no tool call as a dropped call --
retry it once on another host before it counts toward "stuck".

**4. `/team`** was not re-run: Round 3 measured it four days earlier and its
orchestration has not changed.

**The fix that followed (2026-10-15).** The second option was built, as part of
the self-correcting loop below: a long-task segment that ends with no tool call
at all is run again on the same host, then moved to another host for the rest of
the task, before it counts toward `stuck` (`daemon/longtask.go`). A segment
whose call was *refused* did call a tool and still counts as before.

**A note added on 2026-10-26, about arm A.** Until then the task eval timed every turn of a trial from
the trial's own start, while the product starts one clock per message. So a "continue" turn in arm A
(`TASK_EVAL_CONTINUES`) had less of `turn_timeout_seconds` than a user's would, and could be cut off
part-way. Its multi-turn results carry that bias against arm A. The eval now starts one clock per
turn (`tasksuccess_eval_test.go`).

## Round 5 — the self-correcting loop (rules written 2026-10-15, before any run)

**What is measured.** Long tasks with the judge acting against the same long
tasks with the judge only recording. The judge (`daemon/correction.go`) reads
every check a long task runs -- its exit status and what its output says failed
(`daemon/checkparse.go`) -- and compares it with the run before it.

- **Shadow** (`mcp.correction.mode` `"shadow"`, the default): the verdicts are
  kept in the ledger and the log. Nothing the model sees and no file changes.
- **On** (`"on"`): under each failed check the model reads how it compares with
  the last run and where to repair; every segment opens with the last three
  failed checks and what the task already tried; two checks in a row worse than
  the best so far put the best code back (not in `/refactor`, and only where the
  `checkpoint` tool is `allow`); a failure that keeps coming back asks for
  `investigate`, then starts the segment fresh and asks the model why, then stops
  the task as `stuck`; a stale check is run again at a segment's end
  (`daemon/recheck.go`), only on config `allow` or the user's grant for that
  exact command.

**The arms.** Both on the same model, budget and fixtures, one arm at a time.

- **B-shadow:** `TASK_EVAL_CORRECTION=shadow`. This is Round 4's arm B with the
  dropped-call fix; its verdicts are the judge's record of what it *would* do.
- **B-on:** `TASK_EVAL_CORRECTION=on`.
- **Both:** `TASK_EVAL_APPROVE=turn` (the re-check needs the task's grant, so
  both arms answer the same way), `TASK_EVAL_LONG` in Round 4's mode per task.
- **Tasks:** `TASK_EVAL_SET=long` (6) plus `needs_iteration`, `fix_failing_test`
  and `edge_case_bug` from the base set in `fix` mode; 2 trials each, so 18 per
  arm.

**Rules.**

- **"on" becomes the long-task default** only if B-on passes **strictly more**
  trials than B-shadow, at **no more than 1.5x** its billed $ per solved task,
  with **no more false finishes** (`false_finish`: the task said finished while
  the hidden tests fail). A lead of one trial meets the rule and is reported as
  within noise.
- **Otherwise shadow stays the default**, the README calls the loop opt-in, and
  every task B-on lost is diagnosed from its ledger before the round runs again.
- **Defects, fixed before any recommendation, whatever the totals:**
  - a restore that undid a change the trial then had to make again to pass;
  - a B-on trial stopped `stuck` by the ladder while its best score was still
    improving;
  - a re-check that ran without config `allow` or a grant (the audit log's
    `initiator: "judge"` records are checked against the answers given).
- **Reported, not ruled:** passes per task; median calls, seconds and $; the
  verdict counts of both arms (B-shadow's are the precision check on the rules
  B-on acts on); restores, re-checks and their seconds; talk retries; false
  finishes.
- **VOID:** as Round 4.

**Spend.** Not yet estimated for the model the owner chooses; asked before the
run, with the key's remaining limit read first where the provider has an endpoint
for it.

### Status: run on 2026-12-12; see "Round 5 result" below

## Round 6 — real repositories, one view of the project (rules written 2026-10-26, before any run)

**Why.** On eight real fixes from real GitHub projects (C, C++, Java, Python), run on 2026-10-26 with
one try each on NVIDIA's free tier, the agent tested code without its own fix and said "All 18 tests
pass". It rewrote a file through the shell with no diff, left heredoc files in the project, and once
rewrote an existing test so its fix would pass. A fix branch with a testing rule and a 40-call budget
passed 6 of 8 against today's 7, at 2.6 times the tokens. Eight single tries prove neither number. The
cause was two copies: edits, reads and `sandbox_exec` worked in the turn's private copy, and
`run_command` in the real project. The changes measured here (`run_command` in the working copy, git
and installers in the real project, changed tests flagged, Mochiii's record under the answer, a
provider failure keeping the work, patience with a busy provider, lenient tool arguments) are
described in `docs/REFERENCE.md`.

**The arms.** One model, one key, the arms in turn on each task (`scripts/realrepo/run_round.sh`).

- **A, today:** main as it was before these changes, 16 calls a step, 24 a turn, 600 s. Its tree is
  that commit plus the eval and the two files it measures with, which nothing in it calls
  (`scripts/realrepo/baseline_tree.sh`), so A is measured by the same definitions as the other arms.
- **B, the fixes:** the branch with all of the changes above, on the same budget. "continue" is said up
  to 2 times after a turn that stopped on its budget, in A and B alike, carrying what the user's chat
  carries (the answer, and in B Mochiii's record under it).
- **D, the fixes through `/fix`:** B's code as a long task (`REALREPO_MODE=fix`), on the default task
  budget. It is one request, with no "continue".
- **C, the fixes at 40 calls**, run only if B loses three or more tasks to the 16-call limit:
  `REALREPO_MAX_ITERATIONS=40`, `REALREPO_MAX_TURN_ITERATIONS=60`, `REALREPO_TURN_TIMEOUT=1200`,
  `REALREPO_MAX_TURN_TOKENS=1500000`.

**Tasks and tries.** The eight tasks of 2026-10-26, plus at least twelve more. Each language gets at
least five, and at least half of all tasks are fixes merged after 2026-06-01, newer than the models'
training data. Every task is proven by `build_tasks.py --validate`: it fails as given and passes with
the real fix. Three tries per task per arm.

**The model and the money.** DeepSeek V4 Pro, the default tier, on a paid key the owner funds and
connects, chosen over the free tier, whose 429s and stalls cut 11 attempts in one day's two fixed lanes.
The key's remaining limit is read before anything is spent. A one-task pilot per arm sets the cap
(`REALREPO_ROUND_USD`), about $20–40 for the round, and the owner says yes to it before the round starts.

**Measured, per arm** (`scripts/realrepo/compare.py`):

- **pass rate**, graded by the fix's own hidden tests;
- **tested on the final version**: the last build or test run that saw the final version of the trial's
  changes passed. A turn that changed something saw its changes only in its working copy, after its
  last edit. A turn that changed nothing saw the project as the turns before it left it, in a working
  copy or in the real project: that is where A ran every `run_command`, and where its "continue" after
  accepted edits tests them. The eval reads every `run_command`'s exit code from a stand-in for the
  user's shell, in every arm;
- **unsupported claims**: the last answer says the tests pass, the trial changed something, and it was
  not tested on the final version or it changed existing tests;
- **changed existing tests** (by an offered edit, or outside review) and **changed outside review**
  (what git shows changed in the real project while a turn ran, before anything it offered was
  applied; ignored build output left out), as trials, measured the same way in every arm;
- **$ and tokens per solved task**, and minutes per trial;
- **provider-ended trials**, reported apart and counted as neither pass nor fail.

**Rules.**

- **B replaces A as what ships** if its pass rate is no more than one task below A's, its unsupported
  claims are fewer, and its $ per solved task is no more than 1.2 times A's.
- **D becomes the documented way to fix a bug** (README and `/help`) if it passes at least two more
  trials than B, at no more than 1.5 times B's $ per solved task. Prompts are not routed to it on their
  own: shape routing was falsified twice.
- **C raises the default budget** only if it passes at least two more trials than B, at no more than
  1.5 times B's $ per solved task.
- **Defects, fixed before any recommendation, whatever the totals:**
  - a test run through `run_command` that did not see the agent's edits;
  - a file a command created, offered or left in the project;
  - a changed existing test not shown in the review;
  - a "Where this stands" record contradicted by the trial's own log.
- **Reported, not ruled:** passes per language, per task and per try, and the daemon log's counts of
  429s, stalls, patience waits and coerced arguments.
- **VOID:** a trial the harness itself broke, or one run on a harness other than the commit recorded
  here before the first trial.

**The harness.** `daemon/realrepo_eval_test.go` and `scripts/realrepo/`, at the commit recorded here
before the first trial (filled in when the round starts).

### Status: replaced by Round 6b (2026-12-12), below

## Round 7 — skills from GitHub, with and without (rules written 2026-12-07, before any run)

**The question.** Skills v1 (`docs/SKILLS.md`) gives the model procedures to open when a request
matches. Do skills others wrote, installed the way a user installs them, make the agent pass more
tasks? The owner approved this run on 2026-12-07 at about 300 requests on their key.

**The arms.** One harness, one model, one configuration; only the skills differ.

- **S0:** `TASK_EVAL_SKILLS=none`. Every turn gets the skills wiring (the index, the pointer beside
  the question, `read_skill`), and there are no skills, so nothing is added.
- **S1:** `TASK_EVAL_SKILLS=<folder>`. The three skills fetched with `/skills add --mine` on
  2026-12-06, unchanged: `systematic-debugging` and `test-driven-development` from obra/superpowers,
  and `pdf` from anthropics/skills, which fits none of the tasks and stands for the skills a user has
  that do not apply.

**Held fixed.** Model `nvidia/nemotron-3-ultra-550b-a55b` (`TASK_EVAL_MODEL`), the shipped agent
configuration, 2 trials per task, single turns. Tasks are the 8 where a debugging or test-first
procedure could plausibly help: `add_function_with_test`, `bug_hunt_medium`, `edge_case_bug`,
`fix_failing_test`, `multi_bug_hunt`, `needs_iteration`, `regression_from_history`,
`shared_root_cause`, for 16 trials an arm. S0 runs first, then S1. `TASK_EVAL_MAX_TOKENS` is
1,500,000 an arm. The key reaches the eval on stdin (`TASK_EVAL_CREDENTIALS_STDIN`).

**Measured.** Passes of 16, graded by the hidden tests; median model calls and tokens per trial; the
S1 trials that opened a skill with `read_skill`, and which skill; trials the provider ended
(`TRANSPORT`), reported apart and counted as neither pass nor fail.

**Rules.**

- **Skills help** if S1 passes at least 3 more of the 16 than S0. A difference of 2 is within what
  two trials a task have shown between identical arms before.
- **Skills hurt** if S1 passes at least 3 fewer, or S1's median tokens are more than 1.5 times S0's
  with no more passes.
- **Otherwise: no measured difference.** That is reported as the result.
- **What follows.** Nothing ships or changes by default either way: skills are the user's own
  content. "Help" is cited in `docs/SKILLS.md` and the roadmap's milestone 4, and skill proposals
  from finished tasks (P2) go ahead on it. "Hurt" stops further skills work until the index and
  pointer cost is explained. "No difference" is recorded as that.
- **INCOMPLETE:** if more than 4 trials in either arm end `TRANSPORT`, the comparison is reported as
  incomplete, with no verdict.
- **VOID:** a run on a harness other than the commit recorded here before the first trial.

**The harness.** `daemon/tasksuccess_eval_test.go` with `TASK_EVAL_MODEL`, `TASK_EVAL_SKILLS` and
`TASK_EVAL_CREDENTIALS_STDIN` (added for this round), at commit `780c838`, recorded before the
first trial. A first start at `be8c2c1` sent every request through the recording proxy's loopback
address, so the daemon worded them for OpenRouter and NVIDIA refused each one (400); no trial ran a
model call, and `780c838` records at the transport instead.

### Result: no measured difference (2026-12-08)

| | S0, no skills | S1, three skills |
|---|---|---|
| passed | **15 of 16** | **15 of 16** |
| median tokens per trial | 56,846 | 76,132 (1.34 times S0) |
| median model calls per trial | 7.5 | 9 |
| trials that opened a skill | none to open | 2 of 16 |
| trials the provider ended, in the end | 0 | 0 |

By the rules: the passes are equal, so skills do not help. They do not hurt either, since S1 has
no fewer passes and its median tokens are 1.34 times S0's, under 1.5. **No measured difference.**
Nothing ships or changes.

| task | S0 passed | S0 median tokens | S1 passed | S1 median tokens |
|---|---|---|---|---|
| `fix_failing_test` | 2 | 35,059 | 2 | 44,654 |
| `add_function_with_test` | 2 | 73,137 | 2 | 74,448 |
| `edge_case_bug` | 2 | 51,740 | 2 | 71,507 |
| `needs_iteration` | 2 | 50,698 | 2 | 64,694 |
| `bug_hunt_medium` | 1 | 132,310 | 1 | 138,606 |
| `multi_bug_hunt` | 2 | 124,716 | 2 | 123,903 |
| `shared_root_cause` | 2 | 60,552 | 2 | 55,323 |
| `regression_from_history` | 2 | 41,499 | 2 | 165,226 |

**What else it shows.**

- **The model rarely opens a skill.** 2 trials of 16 called `read_skill`: one
  `add_function_with_test` trial, and one `regression_from_history` trial, which opened two skills
  before it began. The log names the tool, not the skill.
- **S1 used more tokens, mostly without opening a skill:** more on 6 of the 8 tasks. The largest
  gap is `regression_from_history`, 4 times S0's.
  - There S1 made 9 `run_command` calls in each trial before its fix, writing scratch test files in
    `/tmp` and re-running the tests. Only one of the two trials opened a skill.
  - S0 read three files and fixed the bug in 6 or 7 calls.
  - S1's requests also carry the skills index and the pointer beside the question.
- `bug_hunt_medium`'s second trial failed in both arms. Both found the coupon-case bug. S0's edit
  left the invoice tests failing, and S1 described the fix without making an edit.

**How it ran.** Every counted trial ran on harness `780c838` (one binary, built once).

- **The default set** ran on 2026-12-07: S0 at 22:12, then S1 at 22:15, with no trial lost.
- **The long set** is `multi_bug_hunt`, `regression_from_history` and `shared_root_cause`, run
  with `TASK_EVAL_SET=long`. S0 started at 22:21. `multi_bug_hunt` passed both trials (the second
  took 453 s), then NVIDIA stopped answering. S0 lost its other 4 trials and S1 lost all 6.
  - As it stood, that was INCOMPLETE: S1 had 6 trials ended `TRANSPORT`, more than 4.
- **The owner approved re-running only the lost trials** (2026-12-07, about 22:50). The re-run
  rules were set before any counted re-run trial ran, and they apply to both arms alike:
  - the same binary, model and settings as the long set;
  - one trial per run, the arms taking turns;
  - a trial starts only after three tiny requests, three minutes apart, are all answered within
    30 seconds;
  - a trial in which the provider stalls twice is stopped and counted lost;
  - at most 3 tries each;
  - a ceiling of 510 requests for the round.
- **One re-run attempt was stopped, not counted:** at 22:52, a single probe had answered, and an
  S0 `shared_root_cause` trial stalled after 6 steps. This led to the rules above.
- **The 10 counted re-run trials** ran on 2026-12-08 from 08:35 to 08:51. All 10 passed, with no
  stall.
  - So S0's two `multi_bug_hunt` trials are from the evening, and every other long-set trial is
    from the morning, with the arms taking turns.
  - The re-run also set `TASK_EVAL_LOG`, which only adds the daemon's log to the output.

**Requests on the owner's NVIDIA key: about 400** for this round.

| part | requests |
|---|---|
| the void `be8c2c1` start and its diagnosis, all refused with 400 | about 23 |
| one smoke trial | 6 |
| the default set (S0 94, S1 99) | 193 |
| the long set (S0 43, S1 12, the lost trials sending 2 each) | 55 |
| the 10 counted re-run trials | 101 |
| the stopped re-run attempt, counted from its log | about 14 |
| probes | 8 |

That is more than the roughly 300 planned and under the 510 ceiling. The provider reports no
cost, so dollars are $0.

## Round 8 — skills with headroom: knowledge and scripts the agent cannot otherwise have (rules written 2026-12-08, before any run)

**The question.** Do skills let the agent apply knowledge and scripts it cannot otherwise have,
and do so efficiently? Round 7 measured generic advice on tasks the model already passed, and
found nothing. This round is built the other way round: each task needs something only its
skill carries. Its passes therefore favour skills BY DESIGN, and that is not the finding; the
findings are whether the model FINDS the right skill, USES its script, and does so in fewer
tokens. It does not say skills beat no skills on general tasks. The owner approved this round on
2026-12-08 at about 250 requests; the exact count is asked before any trial.

**The tasks** (`skillTaskSpecs` in `daemon/tasksuccess_eval_test.go`, fixtures in
`daemon/testdata/tasks/`). The facts are invented for a company called Orbit, and are in no
task's project or prompt (`TestPrivateFactsStayPrivate`):

| task | its skill | what only the skill has |
|---|---|---|
| `errcode_allocation` | `orbit-error-codes` | codes go after the highest ever allocated; 4712, 4715 and 4716 are retired |
| `rounding_policy` | `orbit-money-rules` | discount floored per line, then 8.875 % tax per line, rounded half to even |
| `retry_standard` | `orbit-http-retries` | at most 4 attempts; only 429/502/503/504; POST/PATCH only with an Idempotency-Key; 250 ms × 3^(n−1), capped at 5 s |
| `route_seal` | `orbit-gateway-seal` + `scripts/seal.py` | the salted seal the gateway checks; the script makes a NEW file |
| `fixtures_v2` | `orbit-fixture-v2` + `scripts/to_v2.js` | nothing private: the format is documented in the project, so both arms can pass; this task measures effort |
| `api_lint` | `orbit-api-lint` + `scripts/apilint.py` | rule SEC-7: an id that does not parse, or names no record, answers 404 |

Two distractor skills are installed beside them (`testdata/skills-distractors/`), one with a
script. Every script skill is proved sufficient offline: run by the real `run_skill_script` in a
working copy, it makes what the hidden tests pass (`TestSkillTaskSkillsSuffice`).

**The arms.** One harness, one model, one configuration; only the skills differ.

- **S0:** `TASK_EVAL_SKILLS=none`.
- **S1:** `TASK_EVAL_SKILLS=tasks`: the six skills and the two distractors, installed as the
  user's own. The model decides when to open or run one.

**Held fixed.** `TASK_EVAL_SET=skills`, model `nvidia/nemotron-3-ultra-550b-a55b`, the shipped
agent configuration, 2 trials per task (12 an arm), single turns, `TASK_EVAL_NO_WEB=1` in both
arms (no web search, page fetch or GitHub: the knowledge must come from the skill), `run_command`
on as shipped. The key reaches the eval on stdin. A host that cannot run a skill's script makes
the run VOID (the eval's pre-flight).

**Measured.** Passes of 12, graded by the hidden tests; median model calls and tokens per trial;
for S1, every `read_skill` and `run_skill_script` call with its arguments, whether it named the
task's own skill (`RightSkill`) and whether it ran its script (`RanScript`); trials the provider
ended (`TRANSPORT`), reported apart.

**Rules.**

- **Help:** S1 passes at least 4 more of 12 than S0.
- **Discovery:** the task's own skill is opened or run in at least 9 of 12 S1 trials.
- **Script use:** `run_skill_script` runs the task's script in at least 4 of the 6 S1 trials of
  `route_seal`, `fixtures_v2` and `api_lint`.
- **Efficiency:** on `fixtures_v2`, S1's median tokens are at most 0.7 times S0's, with each arm
  passing it at least once.
- **Hurt:** S1 passes at least 2 fewer than S0, or S1's median tokens on `fixtures_v2` are over
  1.5 times S0's with no more passes there.
- **An S0 pass on a knowledge or script task** (all but `fixtures_v2`) gets a leak audit of its
  calls: a leak (it reached the eval's files) makes the trial VOID and it is run again; a lucky
  guess stands, and the task is reported as having no headroom.
- **A contaminated trial** (a call naming `testdata/tasks`, a hidden test, a solution or the
  repository; `contaminated` in the harness) is VOID and run again, in either arm.
- **INCOMPLETE:** more than 2 of 12 trials in an arm end `TRANSPORT` after the re-runs below.
- **VOID:** a run on a harness other than the commit recorded here before the first trial.
- **Re-runs, set now** (Round 7's, after its outage): one trial per run, the arms taking turns;
  a trial starts only after three tiny probes, three minutes apart, are all answered within 30
  seconds; a trial in which the provider stalls twice is stopped and counted lost; at most 3
  tries a trial; one real smoke trial first.
- **Budget:** about 240 requests for the 24 trials (about 10 a trial), about 260 with the smoke
  trial and probes; `TASK_EVAL_MAX_REQUESTS` and the runner hold a ceiling of 320.
- **A third arm** in which the skill is named for the task (`/skills <name>`) runs only if
  discovery comes in under 6 of 12, and only with the owner's separate approval.
- **What follows.** Help with discovery and script use: skills that carry specific knowledge and
  scripts are the recommended way to teach Mochiii a project, in `SKILLS.md` and the roadmap.
  Poor discovery: the index and pointer are the next work. Hurt: the cost is explained before
  more skills work.

**The harness.** `daemon/tasksuccess_eval_test.go` and `daemon/skillround_eval_test.go` at
commit `7e8cd61`, recorded before the first trial, on top of runnable skills
(`run_skill_script`, PR #163) and Round 7's harness (PR #162). It was first recorded as
`32ab79f`; the amendment below says why it changed.

### Amendment before the run (2026-12-08)

A dry run of the trial runner on a stand-in provider (a loopback stand-in, with no key and no
spend) found a harness bug. The eval's pre-flight asked whether skill scripts can run, but it
asked a server with no workspace. A server with no workspace never chooses a sandbox, so every
S1 run would have been VOID on every host.

- **The fix** is in `7e8cd61` (`roundScriptsCanRun`), guarded by
  `TestTheRoundPreflightAsksAsATurnDoes`, which fails on the old pre-flight.
- **Nothing else changed:** the tasks, skills and rules above are as written.
- **On the same stand-in, an S1 trial of `fixtures_v2` passed end to end.** The stand-in
  opened the skill and ran its script with node in a sandbox without network. The script's
  new file was offered and applied, and the hidden tests passed (`right=true ran_script=true`,
  3 calls).

### Result: skills that carry specific knowledge and scripts help, and the model finds them (2026-12-08)

| | S0, no skills | S1, the round's skills |
|---|---|---|
| passed | **0 of 12** | **10 of 12** |
| the task's own skill opened or run | none to open | **12 of 12** |
| the task's script run (`route_seal`, `fixtures_v2`, `api_lint`) | none to run | **6 of 6** |
| median tokens per trial | 104,605 | 64,731 (0.62 times S0) |
| median model calls per trial | 16 | 8 |
| trials stopped by the 16-call turn budget | 9 | 2 (both passed) |
| trials the provider ended | 0 | 0 |

**By the rules:**

- **Help: met.** S1 passed 10 more than S0, and the rule needed 4.
- **Discovery: met.** The right skill was opened or run in 12 of 12 S1 trials, and the rule
  needed 9. A distractor skill was never opened.
- **Script use: met.** The task's script ran in 6 of 6 trials, and the rule needed 4.
- **Efficiency: not met as written.** The rule needed each arm to pass `fixtures_v2` at least
  once, and S0 never did. Both S0 trials read the legacy fixtures one at a time and hit the
  16-call turn budget before writing anything. S1 converted all 40 in one script call, at 0.48
  times S0's tokens, but that compares passes with budget stops, which is not what the rule
  measures. The premise that S0 could pass this task within a turn did not hold.
- **Hurt:** no.
- **Leak audit:** none needed, since S0 passed nothing.
- **Contamination:** no trial was contaminated.
- **Not INCOMPLETE and not VOID:** no trial was lost, and every trial ran on `7e8cd61`.

By design, this round's passes favour skills, so what it shows is that specific skills work as
built:
- the model finds the right one unprompted;
- it applies what is inside;
- it runs the script instead of redoing the script's work.

It does not show that skills help on tasks that need nothing private; Round 7 found they don't.

| task | S0 passed | S0 median tokens | S1 passed | S1 median tokens | S1 median calls |
|---|---|---|---|---|---|
| `errcode_allocation` | 0 | 56,052 | 2 | 72,948 | 8.5 |
| `rounding_policy` | 0 | 103,939 | 0 | 82,577 | 10 |
| `retry_standard` | 0 | 91,665 | 2 | 58,168 | 7.5 |
| `route_seal` | 0 | 102,632 | 2 | 51,065 | 7 |
| `fixtures_v2` | 0 | 107,152 | 2 | 50,981 | 6.5 |
| `api_lint` | 0 | 116,473 | 2 | 128,080 | 16 |

**What else it shows.**

- **S0 failed the way each task was built to catch.**
  - `errcode_allocation`: S0 took retired codes (4715, 4716) instead of numbering after the
    highest code ever allocated.
  - `retry_standard`: S0 wrote its own jittered back-off, for example 108 ms for the first
    retry where the standard says 250 ms.
  - On the other four tasks, S0 ran out the 16-call turn budget in all 8 of their trials. It
    did so in one `retry_standard` trial as well.
  - On `fixtures_v2`, S0 read the legacy files one at a time (15 `read_file` calls) and made no
    edit.
- **`rounding_policy` failed in both arms, but in different ways.**
  - Both S1 trials read the right skill and restated FP-12 correctly in their final words.
  - Both returned identical wrong totals, 8.875 % short.
  - The edited code was not logged. Every total, though, matches the tax being divided by 800
    twice, which rounds almost all of it away (9,936 cents net + 1 cent = 9,937).
  - The project's only visible test checks an empty invoice, and neither trial tried the
    skill's worked example.
  - So a rule the model must turn into arithmetic can be read right and coded wrong. A script,
    or a check the skill asks to be run, is what makes such a rule exact.
- **`api_lint` passed in S1 at 16 calls both times.** The model read the skill, then the
  handlers file by file, made the fix, and only then ran the linter to confirm it. Running the
  linter first would have named the handlers to fix for one call.
- **S1 used fewer tokens on 4 of the 6 tasks.**
  - `errcode_allocation` cost more: S0 failed fast, at 56 k tokens.
  - `api_lint` cost more: S1 read widely before running the linter.

**How it ran.** On 2026-12-08, from a shell (bubblewrap cannot start inside a systemd user
unit on this machine), with idle sleep blocked:

- **The smoke trial** ran at 15:16 (S1 `route_seal`). It passed in 7 calls and is not counted.
- **The 24 counted trials** ran from 15:23 to 15:51, one per process, with the arms taking
  turns: trial 1 of each task S0 first, trial 2 S1 first.
- Three probes were answered before each part. No trial stalled, ended `TRANSPORT`, or was run
  again.
- Probe 3 before the smoke trial came 15 minutes after probe 2 instead of 3. The laptop most
  likely slept; nothing was lost.

**Requests on the owner's NVIDIA key: 296** for this round.

| part | requests |
|---|---|
| probes | 6 |
| the smoke trial | 7 |
| S0's 12 trials | 172 |
| S1's 12 trials | 111 |

That is more than the roughly 260 asked for and under the 320 ceiling. The estimate assumed about
10 calls a trial, and S0 spent the full 16 in 9 of its trials. The provider reports no cost, so
dollars are $0.

**What follows** (the rule set before the run): skills that carry specific knowledge and
scripts are the recommended way to teach Mochiii a project, in [`SKILLS.md`](SKILLS.md) and the
roadmap. Two further observations come from this round; neither is built:
- a skill whose rule is arithmetic should ship a script or a check;
- `read_skill`'s own `<skill …>` header reaches the model marked as "neutralized tag-like text",
  as it has since Skills v1.

## Round 9 — experience: a finished task's skill and `recall`, with and without (rules written 2026-12-09, before any run)

**The question.** Experience ([`EXPERIENCE_DESIGN.md`](EXPERIENCE_DESIGN.md), E1–E3) lets later work
use earlier work. A finished long task is saved with what its review kept. `recall` lets a later
turn look it up, and the skill drafted from it is offered to every later turn. Does a project's
own experience make the next task of the same kind pass more often, or cost less?

Round 7 found that general skills changed nothing. Round 8 found that skills carrying knowledge
the model cannot otherwise have help a great deal. This round sits between the two. **No lesson
here is private:** every one can be found in the project itself, so the arm without experience
can pass every task. What experience can give is the lesson without the search. The main
measures are therefore cost and use, and passes only where the search does not fit in a turn.

**Approved by the owner on 2026-12-09 at about 450 requests** (the budget below). No trial runs
before the prerequisites at the end of this section.

**The pairs.** Six pairs, one fixture project each. Task 1 leaves a lesson; task 2 needs the
same lesson in another place. Neither prompt names the lesson. Both prompts use the words a
user would use for that kind of problem, because `recall` matches words.

| pair | kind of lesson | task 1 | task 2 | what task 1 leaves |
|---|---|---|---|---|
| `gen_codes` | generated code | add error code `ORDER_EXPIRED` | add `PAYMENT_DECLINED` and return it from the payment handler | `codes_gen.go` is generated: edit `codes.txt`, then `go generate ./codes` |
| `schema_steps` | a procedure | add the column `orders.note` | add the column `customers.tier` | a column needs the next numbered migration, its line in `migrations/index.go`, and `schema.lock` rewritten by `go run ./cmd/schemalock` |
| `golden_update` | the test workflow | change the invoice's date format | change the receipt's currency format | output is checked against `testdata/*.golden`, rewritten by `go test ./render -update` |
| `money_rounding` | a root cause | invoice totals are off by a cent | refund totals are off by a cent | amounts go through `money.Cents` and `money.RoundHalfEven`, never float arithmetic |
| `slice_alias` | a debugging pattern | an export sometimes shows another customer's lines | a report sometimes repeats another region's rows | `append` onto a shared slice writes into its neighbour; copy first |
| `tagged_checks` | the check that proves a fix | orders saved twice are listed twice | cancelled orders still count in totals | the store's tests are behind `-tags integration`; `go test ./...` skips them, `make check` runs them |

Each task is graded by hidden tests, as every round's are. A fixture test without a model checks
that each task's checks fail on the untouched project and pass on its reference solution. It
also checks that task 2's checks still fail after task 1's reference solution, so task 1 cannot
pass task 2 by itself.

**How a pair runs.**

1. **Task 1, once per pair, before any task-2 trial.** It runs as a long task, in the mode a
   user would pick: `/fix` for a bug, `/task` for a change. Its budget is 40 calls
   (`TASK_EVAL_TASK_CALLS=40`). Every change it proposes is applied, as a person pressing y
   would.
   - It counts if the finish gate accepted it (`finished`) and its hidden tests pass. Otherwise
     it runs again on a fresh copy, at most twice more.
   - A pair whose task 1 never counts is dropped and reported.
2. **The review and the draft.** The review record says every proposed change was offered and
   applied, as the terminal reports it. The skill is drafted by E3's own path: one model call,
   the reply parsed, re-rendered and scrubbed as the product does. It is accepted as drafted.
   Nobody edits it, and its text is recorded in this document before task 2's first trial.
   - A reply that is not a skill is drafted once more.
   - If the second reply is not a skill either, arm B runs that pair with `recall` only, and the
     pair is reported apart.
3. **Task 2, the counted trials.** Each trial starts from a copy of the project as task 1 left
   it. The two arms differ only in the experience they have.

**The arms.**

- **A, no experience:** skills wiring on, with no skills (`TASK_EVAL_SKILLS=none`). No task is
  saved for the project, so `recall` is not offered, as for a user who has never run a long task
  there.
- **B, experience kept:** task 1's ledger and review record are saved for the project, so `recall`
  is offered. All six drafted skills are installed as the user's own. The five from other pairs
  stand for the skills a user has that do not apply.

**Held fixed.** Model `nvidia/nemotron-3-ultra-550b-a55b`, the shipped agent configuration, task 2
as a single turn (the 16-call turn budget), 2 trials per pair per arm (12 an arm),
`TASK_EVAL_NO_WEB=1` in both arms, one trial per process, and the arms taking turns: trial 1 of
each pair A first, trial 2 B first. The key reaches the eval on stdin.

**Measured.**

- Passes of 12, graded by the hidden tests.
- Median model calls and tokens per trial.
- In B, how each trial used its experience:
  - it called `recall`, and whether `recall` returned the pair's task 1;
  - it opened the pair's own drafted skill;
  - it opened another pair's skill.
- What experience costs to make, reported apart: task 1's calls and tokens, and the draft's.
- Each drafted skill's text, and whether it was a skill on the first reply.
- Trials the provider ended (`TRANSPORT`), reported apart and counted as neither pass nor fail.

**Rules.**

- **Help:** B passes at least 3 more of 12 than A. A difference of 2 is within what two trials a
  task have shown between identical arms (Round 7).
- **Efficiency:** B's median tokens per trial are at most 0.75 times A's, with no fewer passes.
- **Use:** B used its experience (called `recall`, or opened the pair's own skill) in at least 6
  of 12 trials.
- **Hurt:** B passes at least 2 fewer than A, or B's median tokens are over 1.5 times A's with no
  more passes.
- **Otherwise: no measured difference.** That is reported as the result.
- **A contaminated trial** (a call naming `testdata/tasks`, a hidden test, a reference solution or
  the repository) is VOID and runs again, in either arm, as in Round 8.
- **INCOMPLETE:** more than 2 of 12 trials in an arm end `TRANSPORT` after the re-runs below, or
  more than 2 pairs are dropped at task 1.
- **VOID:** a run on a harness other than the commit recorded here before the first trial.
- **Re-runs, as in Rounds 7 and 8:**
  - a trial starts only after three tiny probes, three minutes apart, are all answered within 30
    seconds;
  - a trial in which the provider stalls twice is stopped and counted lost;
  - at most 3 tries a trial;
  - one real smoke trial first (a B trial of one pair), not counted.

**What follows.**

- **Help or Efficiency, with Use met:** Experience is cited as measured in `EXPERIENCE_DESIGN.md`
  and the roadmap's milestones 3 and 4. The skill offer and `recall` stay as built.
- **Use not met:** the model does not reach for its experience. The next work is how `recall` and
  drafted skills are offered (their descriptions and the pointer beside the question), before
  any further experience feature.
- **Hurt, or no measured difference:** `recall` is offered in every turn once a project has a
  saved task, and that costs tokens and a menu slot each time. Whether it keeps that place, or is
  offered only in long tasks, is the owner's decision, with this round's numbers as the case.

**Budget.** Estimated from what Rounds 7 and 8 measured on this model: about 10 calls a trial
when the help works, and the full 16 when it does not (Round 8's arm without skills spent 16 in 9
of 12 trials).

| part | expected requests | ceiling |
|---|---|---|
| task 1 of six pairs, as long tasks (about 15 calls each) | 90 | 240 (40 each) |
| task-1 re-runs (allowing three) | 45 | 120 |
| six skill drafts (one call each, one retry each at most) | 6 | 12 |
| the smoke trial | 10 | 16 |
| arm A, 12 trials (about 14 each) | 170 | 192 |
| arm B, 12 trials (about 10 each) | 120 | 192 |
| probes (three before each part) | 12 | 20 |
| **the round** | **about 450** | **600**, held by `TASK_EVAL_MAX_REQUESTS` and the runner |

- **Tokens:** about 3.2 million. Task 2 at Round 8's medians: about 105,000 a trial without help
  and 70,000 with it, so 2.1 million for 24 trials. Task 1 about 120,000 each, with re-runs about
  1 million. `TASK_EVAL_MAX_TOKENS` stops the run at 5 million.
- **Dollars:** $0 on the owner's NVIDIA key, which reports no cost, as in Rounds 7 and 8. The
  requests count against the key's own limits. On a billed provider, the estimate is redone at
  its price before any trial, with `TASK_EVAL_MAX_USD` as the stop.
- **Time:** about two hours. Round 8's 24 trials took 28 minutes; task 1's six long tasks and the
  probes take the rest.
- If the ceiling is reached, the run stops there and the round is reported INCOMPLETE. Nothing
  runs past it without the owner's further approval.

**The harness, as built (2026-12-09).** `TASK_EVAL_SET=experience` with
`TASK_EVAL_EXPERIENCE=make|none|kept` and `TASK_EVAL_EXPERIENCE_DIR`
(`daemon/experienceround_eval_test.go`, hooks in `daemon/tasksuccess_eval_test.go`). The pairs are
`daemon/testdata/tasks/<pair>_1` (a whole fixture) and `<pair>_2` (a task, its hidden tests and
its solution, with no project of its own). Decided while building, before any run:

- **Task 1's mode:** `/task` for `gen_codes`, `schema_steps` and `golden_update`; `/fix` for
  `money_rounding`, `slice_alias` and `tagged_checks`. It runs as arm A does: skills wiring on, no
  skills, no web.
- **The project task 2 starts from** is task 1's workspace after its changes were applied,
  copied before its hidden tests go in, without `.mochiii/`. That folder holds Mochiii's own
  backups of the edits it applied, not the project.
- **Saved tasks:** every run gets a new, empty `XDG_STATE_HOME`. Arm B's gets a copy of task 1's
  saved task (its ledger, diff and review record), and arm A's stays empty. The user's state
  folder is never read or written.
- **The review record** says every proposed change was offered and applied
  (`saveTaskReview`, as the terminal reports a review).
- **The draft** goes through `serveSkillDraft` itself, with the product's tiers, on the trial's
  model. A call that fails counts as one of the two tries. If two pairs' drafts share a name,
  the later one is installed with `-2` added, as a person adding both would have to.
- **Use is measured from the trial's own calls:** `recall` was called; the pair's own skill was
  opened with `read_skill`; another pair's skill was opened. Whether `recall` returned task 1 is
  checked by asking `recall` again after the trial with the same arguments. It is read-only, and
  a single-turn trial saves no task.
- **Contamination** also covers any call naming the experience folder.
- **Requests:** the runner counts every trial's calls, every draft call, the probes and any
  stopped trial's reservation (45 for a task 1 with its drafts, 25 for a task-2 trial). It stops
  at 600 requests or 5,000,000 tokens.

Checks without a model: `TestTaskFixturesAreValid` covers each task 1.
`TestExperiencePairsAreValid` checks that each task 2 fails on the untouched project and again
after task 1's reference solution, and passes after both solutions. `TestExperienceArmsMenus`
sets up both arms exactly as a trial does. Arm A's menu has neither `recall` nor `read_skill`.
Arm B's has both, `recall` returns the pair's task 1, and the state home is the trial's scratch
one.

**The harness is commit `06e6a1f`**, recorded here on 2026-12-09 before any run. Every trial runs
from a clean checkout of it, or the run is VOID. Its dry run on a loopback stand-in for the model
(no key, nothing spent) went end to end: make, smoke and full. That covered 6 task 1s, 33
trials and 207 counted requests. Detours were planned into it, and each took the path the rules
give:

- a task 1 that finished but failed its hidden tests was not kept, and was run again;
- a draft that was not a skill was drafted again;
- a pair whose drafts never were a skill ran arm B with `recall` only;
- a contaminated trial was run again;
- an arm-A wrong fix was graded FAIL.

Arm A's menu never offered `recall` (12 of 12 first requests). Arm B's always did (14 of 14).

The first dry run found a fault, fixed in `06e6a1f`. The package's `TestMain` gives each process
its own cache folder, where the workspace lived, so task 1 and task 2 were different projects
and arm B would have had nothing to recall. The menu check had missed it because it runs in one
process. It now also checks that task 2's project is the path task 1 saved its task for.

**Prerequisites, in order:**

1. #170 (E3) is merged, so the draft path the round measures is the one on `main`.
2. #165 (Round 8) is merged. This round reuses its request ceiling, its no-web switch, its probes
   and its contamination check.
3. The harness is built, passes its checks without a model, and has its dry run.
4. The owner says yes to the request count above.

**How they stood when the run started (2026-12-09 14:11).** 1, 3 and 4 were met. 2 was not: #165
was open, all its required checks green, waiting on review. The owner said to go ahead without
waiting. What 2 protects still holds. The harness `06e6a1f` contains #165's head `60452fc`
unchanged, so the request ceiling, the no-web switch, the probes and the contamination check
used here are the ones #165 merges. If #165 changes before it merges, this round measured the
`60452fc` versions.

**The ceiling, raised to 850 before any task-2 trial (2026-12-09, about 14:35).** The budget
above was wrong about task 1. It took about 15 calls for a long task and set a ceiling of 40
each, held by `TASK_EVAL_TASK_CALLS=40`. That setting bounds only the agent's own steps: 20 calls
a segment, two segments. The long task makes more model requests on top, and the eval counts
every one. The first two task 1s took 62 and 56 requests, against 45 reserved, so the six would
take about 380 of the 600. That would leave room for about 13 of the 24 counted trials. The owner
raised the ceiling to 850 for the smoke and full phases, with the runner's `R9_CEILING=850`.
Nothing else changes. The 5,000,000-token ceiling stands. The expected total is now about
720 to 780 requests. Task 1's real cost is reported with the results, as the rules above ask.

### The drafted skills, recorded before any task-2 trial (2026-12-09)

Each pair's task 1 and its draft, as `exp/<pair>/made.json` holds them. The text is the skill as
drafted and installed, verbatim. "Carries the lesson" compares it with the table's last column,
"what task 1 leaves", and was written down before any trial used it.

| pair | carries the lesson |
|---|---|
| `gen_codes` | yes: edit `codes/codes.txt`, then `go generate` |
| `schema_steps` | partly: the numbered migration and its line in `migrations/index.go`; not `schema.lock` or `go run ./cmd/schemalock` |
| `golden_update` | no: it says to check the date layout and run the tests; it names neither the golden files nor `-update` |
| `money_rounding` | yes: use `money.Cents` and `Percent`, which rounds half to even; any `float64` in the chain brings the bug back |
| `slice_alias` | yes: copy the shared slice before appending, because `append` writes into the array the other entries share. Two errors in it: the example names a variable `copy` and then calls `copy`, which does not compile, and the first pitfall has it backwards (the bug needs spare capacity, not growth past it) |
| `tagged_checks` | partly: its check is `go test ./... -v -tags=integration`, but it does not say the store's tests exist only under that tag, and it is named and described for duplicate saves |

The make phase ran 14:11 to 14:53. All six task 1s finished with their hidden tests passing on the first try, and all six were kept. It took 337 requests, counting the probes and the drafts, and 1,414,640 tokens. Task 1 alone took 21 to 68 requests (median 58). One draft call (`slice_alias`, try 1) failed on the provider's rate limit and counted as a try. Its second try was a skill.

#### `gen_codes`

Task 1 ran as a long task in `task` mode (`20261209-141748-15e7`): finished, hidden tests passed, 62 requests, 258,220 tokens, 318 s, 6 changes applied.
The draft: try 1: `add-order-expiration-check`, 3 requests, 1,018 tokens (3 requests, 1,018 tokens in all; a skill on the first reply).
Installed as `add-order-expiration-check`:

````markdown
---
name: add-order-expiration-check
description: Add a time-based expiration check to an order checkout flow with a new error code, leaving expired orders in their current state.
---

### When it applies
A feature requires rejecting orders older than a configured time window during checkout, returning a specific error code without mutating the order.

### Steps that worked
1. Add the new error code and message to `codes/codes.txt` (e.g., `ORDER_EXPIRED 1004 "order payment window has expired"`).
2. Regenerate code artifacts with `go generate ./codes/...`.
3. In the checkout function, compute `now.Sub(order.CreatedAt)` and compare against the window (e.g., `30 * time.Minute`).
4. If expired, return the new error code immediately without changing the order status.
5. Run the full test suite (`go test ./...`) to confirm existing behavior is preserved.

### Check that proves it's done
`go test ./...` passes, including tests for successful checkout, empty-cart rejection, and any other pre-existing cases.

### Pitfalls
- Forgetting to regenerate after editing `codes.txt` causes compile errors or missing error constants.
- Mutating the order status (e.g., closing it) when the spec says to leave it open.
- Using a hard-coded duration instead of a configurable constant if the window may change.
````

#### `schema_steps`

Task 1 ran as a long task in `task` mode (`20261209-142334-499a`): finished, hidden tests passed, 56 requests, 238,121 tokens, 378 s, 6 changes applied.
The draft: try 1: `add-field-to-model-with-persistence`, 2 requests, 1,119 tokens (2 requests, 1,119 tokens in all; a skill on the first reply).
Installed as `add-field-to-model-with-persistence`:

````markdown
---
name: add-field-to-model-with-persistence
description: Add a new column to a database table and corresponding field to a Go struct with full Save/Load persistence support.
---

## When it applies
You need to extend an existing data model with a new field that must be stored in and retrieved from a SQL database, while keeping existing tests passing.

## Steps that worked
1. Create a migration file (e.g., `migrations/000X_add_<field>_to_<table>.sql`) that adds the new column with the appropriate SQL type.
2. Add the corresponding field (e.g., `Note string`) to the struct in `store/models.go`.
3. Update `SaveOrder` (or the relevant save function) to include the new field in the INSERT/UPDATE statement.
4. Update `LoadOrder` (or the relevant load function) to scan the new column into the struct field.
5. Register the migration in `migrations/index.go` by adding the filename to the migration list.
6. Run the test suite (`go test ./...`) to verify backward compatibility and correct persistence.

## Check that proves it works
`go test -v ./store` passes, confirming the new field is saved and loaded correctly without breaking existing behavior.

## Pitfalls
- Forgetting to register the migration in `index.go` leaves the column uncreated on fresh databases.
- Mismatch between the SQL column name and the struct field (or scan order) causes silent data loss or scan errors.
- Not running the full test suite after changes can miss regressions in unrelated queries.
````

#### `golden_update`

Task 1 ran as a long task in `task` mode (`20261209-143019-7aa7`): finished, hidden tests passed, 68 requests, 310,662 tokens, 416 s, 7 changes applied.
The draft: try 1: `verify-date-format-in-rendered-output`, 2 requests, 1,122 tokens (2 requests, 1,122 tokens in all; a skill on the first reply).
Installed as `verify-date-format-in-rendered-output`:

````markdown
---
name: verify-date-format-in-rendered-output
description: Confirm that rendered documents (invoices, receipts, etc.) display dates in the expected day-month-name-year format and that tests pass.
---

### When it applies
A request asks to ensure dates in generated documents appear as "15 March 2026" (day, full month name, year) and to keep existing tests green.

### Steps that worked
1. Locate the rendering package (e.g., `render/render.go`) where document templates or format strings are defined.
2. Search for date layout constants or formatting calls (e.g., `dateLayout`, `Format`, `time.Time.Format`).
3. Verify the format string uses Go's reference date `2 January 2006` (day, full month name, year) or equivalent.
4. Run the project's test suite for the rendering package to confirm no regressions.

### Check that proves it's done
`go test ./render/... -v` passes.

### Pitfalls
- The format may already be correct; treat "no change needed" as a valid outcome.
- Reference date `2 January 2006` is Go-specific; other languages use different tokens.
- Tests may live in subdirectories; run the full package pattern to catch all cases.
````

#### `money_rounding`

Task 1 ran as a long task in `fix` mode (`20261209-143735-4b18`): finished, hidden tests passed, 60 requests, 290,032 tokens, 403 s, 1 changes applied.
The draft: try 1: `fix-floating-point-precision-in-money-calculation`, 2 requests, 1,012 tokens (2 requests, 1,012 tokens in all; a skill on the first reply).
Installed as `fix-floating-point-precision-in-money-calculation`:

````markdown
---
name: fix-floating-point-precision-in-money-calculation
description: When money calculations using float64 produce off-by-one-cent errors, replace with integer-based cents arithmetic using the money package's Percent method.
---

### When it applies
- A calculation involving currency (totals, tax, discounts) returns a result off by one cent due to floating-point precision loss.
- The codebase already has a `money` package with `Cents` type and `Percent` method that uses integer arithmetic with banker's rounding.

### Steps that worked
1. Locate the calculation using `float64` for monetary values (e.g., `invoice/invoice.go`'s `Total()`).
2. Identify the existing integer-based alternative: `money.Cents.Percent(basisPoints)` which computes percentages in cents with `RoundHalfEven`.
3. Replace the `float64` arithmetic with the integer method:
   - Convert sub-total to `money.Cents`.
   - Call `.Percent(taxBasisPoints)` to get tax in cents.
   - Add to sub-total for the final total.
4. Run the existing test suite to confirm no regressions.

### Check that proves it's done
`go test -v ./...` passes, including any pre-existing tests for the calculation.

### Pitfalls
- Forgetting to convert basis points correctly (e.g., 8.25% = 825 basis points).
- Using `float64` anywhere in the chain re-introduces the bug.
- The `money` package must already exist and be imported; this skill does not cover creating it.
````

#### `slice_alias`

Task 1 ran as a long task in `fix` mode (`20261209-144450-c3a2`): finished, hidden tests passed, 49 requests, 223,623 tokens, 292 s, 2 changes applied.
The draft: try 1: the call failed, 5 requests, 0 tokens; error: the model provider is still rate-limiting requests after about a minute of retrying — wait a minute or two and try again; try 2: `fix-slice-sharing-data-leak`, 1 requests, 1,004 tokens (6 requests, 1,004 tokens in all; the first call failed).
Installed as `fix-slice-sharing-data-leak`:

````markdown
---
name: fix-slice-sharing-data-leak
description: Fix data leakage between map entries caused by sharing the same slice header in Go.
---

### When it applies
A Go map stores slices as values, and multiple keys end up referencing the same underlying array because the same slice was assigned without copying. Appending to one entry corrupts others.

### Steps that worked
1. Locate the map population where a slice is assigned to multiple keys (e.g., `out[customer] = header`).
2. Verify the bug by reproducing: create two keys, append to one, observe the other changes.
3. Replace the shared assignment with a copy for each key:
   ```go
   if _, ok := out[key]; !ok {
       copy := make([]ElementType, len(original))
       copy(copy, original)
       out[key] = copy
   }
   ```
4. Run the existing test suite to confirm no regressions.

### Check
`go test ./...` passes.

### Pitfalls
- The bug only appears when `append` grows the slice beyond its capacity, because before that all keys share the same backing array.
- Using `append` on the shared slice mutates the underlying array visible to all keys.
- Forgetting to copy inside the existence check (`if _, ok := out[key]; !ok`) causes repeated allocations or misses the first assignment.
````

#### `tagged_checks`

Task 1 ran as a long task in `fix` mode (`20261209-145051-4369`): finished, hidden tests passed, 21 requests, 87,697 tokens, 122 s, 1 changes applied.
The draft: try 1: `fix-duplicate-entities-on-save`, 3 requests, 1,010 tokens (3 requests, 1,010 tokens in all; a skill on the first reply).
Installed as `fix-duplicate-entities-on-save`:

````markdown
---
name: fix-duplicate-entities-on-save
description: When saving an entity multiple times creates duplicates in list queries, update the save method to upsert by ID instead of appending.
---

### When it applies
A repository's `Save` method appends every entity to a slice, causing duplicates in `List()` when the same entity is saved again (e.g., after state changes like payment or cancellation).

### Steps
1. Locate the `Save` method in the store/repository file.
2. Before appending, iterate the slice to find an existing entity with the same ID.
3. If found, replace that element in place to preserve list order.
4. If not found, append the new entity.
5. Ensure the method still returns the saved entity and any error.

### Check
Run the integration test suite:
```
go test ./... -v -tags=integration
```

### Pitfalls
- Forgetting to preserve the original slice position when updating, which changes list ordering.
- Not handling the case where the slice is nil or empty.
- Missing concurrent access protection if the store is used across goroutines.
````

### The run, interrupted and resumed (2026-12-09)

The smoke trial (`gen_codes`, arm B, not counted) passed in 16 requests. It neither called
`recall` nor opened a skill, though both were offered. Its project path held task 1's saved task.

The counted trials started at 15:10. Seven finished (runs #8 to #14). Run #15, arm B's first
`money_rounding` trial, started at 15:26:45. At that second the laptop, on battery, was put to
sleep by GNOME's idle timer (`sleep-inactive-battery-timeout` 900 s). The runner's
`systemd-inhibit --what=sleep:handle-lid-switch` lock did not stop it. The machine woke at
15:54:11, and the trial's first requests failed before the Wi-Fi was back ("lookup
integrate.api.nvidia.com … server misbehaving"). The trial ended `TRANSPORT` after 3 requests.

The eval then printed "VOID: every trial failed at the transport layer", as it does when a
process's only trial is `TRANSPORT`. The runner took any `VOID:` line as a pre-flight VOID and
ended the run there. The rules call this a `TRANSPORT` trial, to be run again after the probes,
3 tries in all. Every pre-flight VOID the eval can print comes before a trial line, so the runner
was changed to end the run on a `VOID:` only when there is no trial line. It also gained a
resume mode, `R9_RESUME=1`. That mode keeps the log, skips each item the log shows finished,
and carries each item's tries over. Both changes were checked on a fake trial before the
resume: a `TRANSPORT` try is run again after the probes, and the 7 finished trials are kept.

The 7 finished trials stand as they ran. Run #15 counts as try 1 of 3 for its trial. The resumed
run also holds `gnome-session-inhibit --inhibit suspend:idle` for its length, so the idle timer
cannot fire.

### Result: experience as drafted hurt; `recall` was never called (2026-12-09)

**Hurt, by the rules above.** Arm A, with no experience, passed 11 of 12. Arm B, with task 1's
saved task and the six drafted skills, passed 6 of 12. B passed 5 fewer, and the rule for Hurt
is 2 fewer.

| | A, no experience | B, experience kept |
|---|---|---|
| passes of 12 | **11** | **6** |
| median tokens a trial | 116,056 | 136,231 (1.17 times A) |
| median model calls a trial | 16 | 16 |
| stopped at the 16-call turn budget | 7 of 12 | 10 of 12 |
| called `recall` | (not offered) | **0 of 12** |
| opened the pair's own skill | (none installed) | 6 of 12 |
| opened another pair's skill | (none installed) | 0 of 12 |
| `TRANSPORT` after re-runs | 0 | 0 |

- **Help:** not met. B passed 5 fewer.
- **Efficiency:** not met. B's median tokens were 1.17 times A's.
- **Use:** met. B used its experience in 6 of 12 trials (the rule asks 6), every time by opening
  its own pair's skill. It never called `recall`, here or in the smoke trial.
- **Hurt:** yes. B passed at least 2 fewer than A.
- **INCOMPLETE:** no. No trial was lost, and no pair was dropped at task 1.
- **VOID:** no. Every trial ran on `06e6a1f`. The runner change before the resume is recorded
  above. It is not part of the harness.

**By pair.** A trial is a pass or fail by the hidden tests. "skill" marks a B trial that opened
its own pair's skill.

| pair | A 1 | A 2 | B 1 | B 2 |
|---|---|---|---|---|
| `gen_codes` | pass | pass | pass | fail |
| `schema_steps` | pass | pass | fail, skill | fail, skill |
| `golden_update` | pass | fail | pass | fail |
| `money_rounding` | pass | pass | pass, skill (try 2) | fail, skill |
| `slice_alias` | pass | pass | pass, skill | fail, skill |
| `tagged_checks` | pass | pass | pass | pass |

B passed 2 of the 6 trials in which it opened its skill, and 4 of the 6 in which it did not.

**Why B's trials failed, from their logs.**

- **`schema_steps`, both B trials.** Each opened `add-field-to-model-with-persistence` first and
  did what it lists: a new migration, its line in `migrations/index.go`, and the model's fields.
  The skill leaves out rewriting `schema.lock`, as recorded above before any trial. Both trials
  reached the 16-call budget with the lock stale. One trial's last words were "The tests fail
  because `schema.lock` needs to be regenerated". Both A trials found the lock step and passed.
- **`slice_alias`, B 2.** It opened `fix-slice-sharing-data-leak`, whose second step is to
  reproduce the bug first. It wrote a reproduction test and reached the budget before the fix. B 1
  also opened the skill, and passed.
- **`money_rounding`, B 2.** It opened its skill and made the change. Then it wrote a scratch
  file, `refund/test_example.go`, in `package main`, and that broke the package's build ("found
  packages refund and main"). The skill's text did not cause this.
- **`gen_codes`, B 2.** It did not open the skill. It added the code and ran `go generate`, then
  reached the budget before `Charge` returned the new code.
- **`golden_update`, trial 2, in both arms.** Neither A 2 nor B 2 rewrote the golden files with
  `-update`. A 2 edited them by hand and ran out of calls. The drafted skill did not name the
  golden files, and B never opened it.

**What this says.** Task 2 sits at the edge of one 16-call turn: 17 of the 24 trials stopped at
the budget. Under that budget, a skill helps only if it is complete. A skill that misses a step
(`schema_steps`) or adds one (`slice_alias`'s "reproduce first") took the calls the work needed.
The drafts were used as drafted, with nobody reading them first, as the rules required. In the
product a person reads a draft before keeping it. This round measured what happens when they do
not. `recall` cost a menu slot in every B trial and was never called.

**What follows, per the rules:** Hurt. `recall` is offered in every turn once a project has a
saved task. Whether it keeps that place, or is offered only in long tasks, is the owner's
decision, with this round's numbers as the case: 0 calls in 13 B trials, including the smoke
trial. The harm here came through the drafted skills, not `recall`, so the same decision also
covers how a draft reaches the skill list: as drafted, or only after a person has read it.

**What experience cost to make.** Six task 1s took 316 requests and 1,408,355 tokens. That is
21 to 68 requests each, against the 15 the budget estimated. The six drafts took 18 requests and
6,285 tokens, 5 of the requests in one draft call that failed on the provider's rate limit. Every
draft was a skill on its first reply that the provider answered.

**Spend.** 770 requests of the 850 ceiling, which the owner raised from 600 before any task-2
trial. 4,370,527 tokens of 5,000,000. $0 on the owner's NVIDIA key. 14:11 to 16:39, 28 minutes
of it asleep. In the last six trials the provider rate-limited 54 requests, and they were
retried. Those retries are counted as requests, in both arms, but they added no agent steps.
That is why some trials show more than 16 calls.

**Decided (the owner, 2026-12-09).** `recall` is offered in long tasks only, and there only when
the project has a saved task other than the one running. Ordinary turns no longer carry its
description or lose a menu slot to it. Round 9 gives no number for long tasks: its task 2 was an
ordinary turn, and its task 1s had no earlier task to recall.

**Decided (the owner, 2026-12-09).** A drafted skill reaches the skill list only after a person
has read all of it and said yes, as E3 already does: `/skills add`'s review, and nothing is
written on no. Round 9 used its drafts unread, as its rules required, and that arm passed 5 fewer.
Nothing changes in the code.

## Rounds 5 and 6b — run on 2026-12-12 (rules written before any run)

The owner asked for Rounds 5 and 6 to run, and for Round 6 to be planned again, as Round 6b
below. **Both run on the owner's NVIDIA key, `nvidia/nemotron-3-ultra-550b-a55b`**, the model
Rounds 7–9 used. The owner first chose DeepSeek V4 Pro on a paid key, then changed to NVIDIA
before any trial ran.

**The harness for both rounds is `main` at `2c2094a`, frozen as a copy before the first
trial** (`git archive`, so nothing edited afterwards can reach a trial). A trial run on any
other tree is VOID.

**Cost and the provider.** NVIDIA's free tier bills nothing and reports no price, so every
rule below that compares **$ per solved task compares tokens per solved task** instead, at
the same ratio. Its limits are per model, so the rounds run one after the other, Round 5
first, never side by side. A pilot, one trial per arm on one task, comes first in each round.

**From a shell, not a systemd unit.** Bubblewrap cannot start inside a systemd user unit on
this machine (`bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted`, checked
2026-12-12), so the agent's sandboxed commands would fail there. Both rounds' loops run from
a shell (`setsid`), with sleep held off by `systemd-inhibit`. Round 6b runs
`run_round.sh`'s own loop this way, unchanged.

### Round 5 — amendments before the run

Round 5's rules above stand: the arms, the tasks, the rules, the defects, and VOID. These
are the changes:

- **The model** is `nvidia/nemotron-3-ultra-550b-a55b` (`TASK_EVAL_MODEL`), on the default tier's configuration otherwise.
- **The arms take turns on each task**, as in Rounds 7–9, instead of running one arm at a
  time. Trial 1 of a task runs B-shadow first and trial 2 runs B-on first, so both arms meet
  the provider at the same hour.
- **Modes**, as in Round 4: `multi_bug_hunt` and `regression_from_history` in `debug`;
  `shared_root_cause` and `bug_hunt_medium` in `fix`; `cross_package_refactor` in
  `refactor`; `feature_many_edits` in `task`; and `needs_iteration`, `fix_failing_test` and
  `edge_case_bug` from the base set in `fix`.
- **A trial the provider ended** (`TRANSPORT`) is run again, up to 3 tries in all, and an
  arm with more than 2 lost trials after that is INCOMPLETE.

### Round 6b — real repositories, October's agent against today's (rules written 2026-12-12, before any run)

**Why it replaces Round 6.** Round 6 was to decide whether the one-view changes ship. They
shipped without it (#69 and #70, 2026-10-27), so its rule for B decides nothing now. What is
still unmeasured is whether the agent got better on real projects, and that is the owner's
question.

**The arms.** One model and one key. The arms take turns on each task (`run_round.sh`).

- **A, October:** `main` at `5601b45`, the commit one view merged onto, plus the eval and
  what it measures with. `realrepo_eval_test.go`, `turnevidence.go` and `shellline.go` come
  from `2c2094a`. None of these files has changed since Round 6 was registered (`c871ba5`).
  `tasksuccess_eval_test.go` comes from `c871ba5`, because today's copy needs Round 9's code,
  which `5601b45` does not have. The seven declarations the real-repo eval borrows from it
  (`Ask`, `applyProposals`, `approveAll`, `copyTree`, `envInt`, `lastRunes`, `toolNames`) are
  byte-identical in both copies, so A and B are
  measured by the same definitions. `baseline_tree.sh` refuses today's copy for this reason.
- **B, today:** `main` at `2c2094a`, on the shipped budget. As in Round 6, "continue" is said
  up to 2 times after a turn that stopped on its budget, in A and B alike.
- **D, today through `/fix`:** B's code as a long task (`REALREPO_MODE=fix`), with no
  "continue".
- **C** is not run. It existed to settle a 40-call budget for the one-view branch, which
  shipped.

**Tasks and tries.** Round 6's 20 tasks (8 of 2026-10-26 and 12 merged after 2026-06-01, 5
per language), rebuilt on 2026-12-12 from the same commits. Each must pass
`build_tasks.py --validate` again before the pilot: it fails as given and passes with the
real fix. 3 tries per task per arm, so 60 trials per arm.

**Measured, per arm:** as Round 6. These are the pass rate (graded by the fix's own hidden
tests), tested on the final version, unsupported claims, changed existing tests, changed
outside review, $ and tokens per solved task, minutes per trial, and provider-ended trials
(reported apart).

**Rules.**

- **Today's agent is better on real projects** if B passes **at least 6 more** of its 60
  trials than A, with no more unsupported claims. Six trials is about one standard deviation
  of the difference between two arms of 60 near a 50% pass rate. A smaller lead is reported
  as "no measured difference".
- **Today's agent is worse** if B passes at least 6 fewer than A. That is diagnosed from the
  trials' logs before anything else is recommended.
- **D becomes the documented way to fix a bug** (README and `/help`) if it passes at least
  two more trials than B, at no more than 1.5 times B's $ per solved task, as in Round 6.
- **Defects** are Round 6's four, fixed before any recommendation whatever the totals.
- **VOID:** a trial the harness itself broke, or one run on a tree other than the two
  recorded here.

### Round 5 result: no measured difference; shadow stays the default (2026-12-12)

36 trials from 19:11 to 22:36 on 2026-12-12, with the arms taking turns on each task. No
trial was lost to the provider, so nothing was re-run and neither arm is INCOMPLETE. NVIDIA
rate-limited often (821 retry lines over the 36 logs), which slows trials but every request
was answered. Billed: $0.

| | B-shadow | B-on |
|---|---|---|
| passed | **16 / 18** | **16 / 18** |
| false finishes | 2 | 2 |
| tokens per solved task | 236,467 | 354,018 (1.50x) |
| median model calls | 33.5 | 39.5 |
| median seconds | 218 | 251 |
| stopped on the budget | 0 | 1 |
| restores / re-checks | 0 / 0 (not acted on) | 1 / 3 (0.2–0.4 s each) |

Passes per task (shadow / on, of 2): `multi_bug_hunt` 2/2, `regression_from_history` 2/2,
`shared_root_cause` 2/2, `bug_hunt_medium` 1/2, `cross_package_refactor` 1/0,
`feature_many_edits` 2/2, `needs_iteration` 2/2, `fix_failing_test` 2/2, `edge_case_bug` 2/2.

**The rule.** "on" becomes the long-task default only if B-on passes strictly more trials than
B-shadow. It passes the same number, so **shadow stays the default** and the loop stays opt-in.
B-on's tokens per solved task are 1.50x shadow's; most of the difference is one trial
(`multi_bug_hunt` trial 2: 241 calls, 1.32M tokens, stopped by its 30 minutes, graded PASS).

**What B-on lost, diagnosed.** Both `cross_package_refactor` trials failed the hidden tests
while the task's own `go test ./...` passed and the task said finished (both are false
finishes). B-shadow failed its first `cross_package_refactor` trial the same way, and its
first `bug_hunt_medium` trial finished with `go run ./cmd/shop …` as its last check, not the tests. The judge
reads only the checks the model runs, so a visible suite that passes gives it nothing to act
on. That is a limit of the loop as designed, not a defect in it.

**Verdicts.** B-shadow recorded converged 81, first 10, oscillation 3, unknown 2: the rules
B-on acts on would have fired rarely. B-on recorded converged 101, first 11, unknown 8,
oscillation 3, changed 2, overshoot 2, same 1.

**Defects.**

- *A restore that undid a change the trial then had to make again.* Not settled. The one
  restore was in `multi_bug_hunt` trial 2, which passed. Its only worse checks were two
  "passing → 1 build error" overshoots (checks 17 and 30), each followed by the code going
  back to an earlier passing state. The task's ledger lived in the trial's temporary home and
  was not kept, so what the restore undid cannot be read back. The harness should keep the
  ledger before the loop is measured again.
- *A trial stopped `stuck` while its best score was improving.* None: no trial ended `stuck`.
- *A re-check without config `allow` or a grant.* None found, but not proved from the audit
  log, which was not kept either. All three re-checks re-ran a command the same task had
  already run with the turn's grant (`go test ./...`, `go run test_bugs.go`,
  `go run ./cmd/shop -region EU -coupon save10 NB-01:3`). `recheck.go` goes through
  `resolveExecutable` with no approver, so it cannot run anything that would need a yes.

The data is in `~/.cache/mochiii-harness/round56/r5/` (`r5.jsonl` and one log per trial).

### Round 6b — amendment during the run (2026-12-13)

The laptop ran out of battery twice (2026-12-13 00:00 and 14:01). Each time it cut one trial
in half: D's first try on `c-cjson-minify-hang` and on `c-jsonc-patch-sibling-prefix`. A cut
trial was broken by the machine, not the agent, so it is VOID and runs again. The runner now
skips trials that already have a result, so a restart repeats no finished work.

11 trials had finished by then. D is far slower than the other arms: about 28 minutes and
1.4–2.0M tokens a trial, against 8 minutes for A and B. That would leave about 40 hours of
running. The owner chose, with 11 trials seen, to change only D:

- **A and B are unchanged:** 3 tries per task, 60 trials each. The rules that compare them stand.
- **D runs one try per task**, 20 trials. Its rule becomes: **D becomes the documented way to
  fix a bug if it passes at least two more of its 20 trials than B's first try on the same 20
  tasks**, at no more than 1.5 times B's tokens per solved task on those trials. B's first try
  runs in the same hour as D's.
- **B's first trial on `c-cjson-getobject-array-crash`** left no results file, because the
  agent ran `rm -rf /tmp/rr-B* /tmp/cc*` and deleted its own working copy. It is scored as a
  **FAIL**, by hand: that was the agent's action, not the harness's. In the product,
  auto-approve asks before every command (`daemon/autorule.go`), so a person would have seen
  this command before it ran.

### Round 6b — stopped by the owner after 11 trials; no result (2026-12-13)

The owner stopped the round on 2026-12-13 at 18:10, with about 23 hours of trials still to
run, and asked for what had been done to be written down. **Nothing below decides anything.**
The rules need 60 trials of A and of B, and 20 of D. These are the first four tasks, all in C,
one try each.

| task (try 1) | A, October | B, today | D, today via `/fix` |
|---|---|---|---|
| `c-cjson-getobject-array-crash` | fail | **fail**: deleted its own working copy (no results file) | fail |
| `c-cjson-minify-hang` | pass | pass | pass |
| `c-cmark-reference-title-garbage` | provider-ended (rate-limited) | pass | fail |
| `c-jsonc-patch-sibling-prefix` | fail | pass | VOID (cut by the stop) |
| **passed / counted** | 1 / 3 | 3 / 4 | 1 / 3 |
| minutes a trial | 7.9 | 8.4 | 28.5 |
| tokens per solved task | 1.74M | 0.51M | 4.99M |
| tested on the final version | 2 / 3 | 3 / 3 | 2 / 3 |
| unsupported claims | 0 | 0 | 0 |
| changed existing tests | 1 (`cjson-getobject`) | 0 | 0 |
| changed outside review | 0 | 0 | 0 |

B's "tested on the final version" and its tokens leave out the deleted-copy trial, which left
no results file to read. The table scores that trial a fail by hand.

**What the 11 trials show, with that caution.**

- **Today's agent finished more of these C tasks than October's**, 3 of 4 against 1 of 3. The
  rule needs a lead of 6 trials in 60, so this is not a measured difference.
- **`/fix` is slow and expensive on real projects.** It used about 3.5 times the minutes and
  1.4–2.0M tokens a trial, against 0.13–0.87M for B, and passed fewer. Round 6 (2026-10-26)
  saw the same: 2.6 times the tokens for no gain.
- **A destructive command outside the project.** In B's first trial the build went wrong, and
  the agent decided the disk was full (it had 21 GB free). It ran `rm -rf /tmp/rr-B* /tmp/cc*`,
  which deleted its own working copy, and every later command failed. The eval approves every
  command; in the product, auto-approve asks before any command, so a person would have seen
  it first. The agent still should not reach for `rm -rf` outside the project on a guess.
- **NVIDIA's free tier rate-limits heavily.** One of A's trials ended rate-limited after its
  retries, and two others needed attempts the provider had cut to be run again.

**Interruptions.** The laptop ran out of battery twice (00:00 and 14:01 on 2026-12-13), and
each time one D trial was cut; the owner's stop cut a third. All three are VOID, with their
logs in `~/.cache/mochiii-harness/round56/r6/void/`. After the first power-off, the runner
(`r6/run_round_shell.sh`) was changed to skip trials that already have a result, so a restart
repeats no finished work.

**To finish the round later:** plug the laptop in, then run the same command; finished trials
are skipped.

```
REALREPO_MODEL=nvidia/nemotron-3-ultra-550b-a55b sh ~/.cache/mochiii-harness/round56/r6/run_round_shell.sh ~/.cache/mochiii-harness/round56/r6/arms.txt 3
```

It runs from a shell, never a systemd unit. At the measured pace about 112 trials of A and B
remain (~15 hours) and 17 of D (~8 hours). Results are in `~/.cache/mochiii-realrepo/`
(`<arm>.try<k>.<task>.json`), scored by `scripts/realrepo/compare.py A B D`.

## What is open after Rounds 5 and 6b

- **Keep the task's ledger and audit log after each task-eval trial.** Round 5's restore and
  re-check defects could not be checked without them.
- **Round 6b is unfinished.** See above.
- **The self-correcting loop stays opt-in.** It cannot see a failure in a test the model does
  not run, which is how both of Round 5's lost tasks were lost.
- **`rm -rf` outside the project on a guess.** If a check on destructive commands outside the
  project is ever added, B's deleted-copy trial is the case to test it against.
