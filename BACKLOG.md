# Backlog — what is still open

**Rewritten 2026-12-12.** This file lists only work that is still open. Each row
was checked against the code on `main` (`24a5c08`) on that day, not carried over
from an earlier note. The rewrite was needed because the previous version had
gone stale: it listed work that had shipped as still to do, and it contradicted
itself in five places.

The previous file, all 1,263 lines of it, is kept word for word in
[`docs/ARCHIVE/BACKLOG_2026-12.md`](docs/ARCHIVE/BACKLOG_2026-12.md), together
with a list of the claims in it the rewrite found stale. Work finished before
2026-08-01 is in [`docs/ARCHIVE/BACKLOG_2026-07.md`](docs/ARCHIVE/BACKLOG_2026-07.md).

| Question | Document |
|---|---|
| Where do I start? | [`docs/HANDOFF.md`](docs/HANDOFF.md) — entry point; [`docs/README.md`](docs/README.md) catalogues everything else |
| What are we doing next? | [`docs/ROADMAP.md`](docs/ROADMAP.md) — **the current plan**: direction, order of work, how each item is measured |
| What bugs are open? | [`docs/OPEN_ITEMS.md`](docs/OPEN_ITEMS.md) — read the Status column; **open: 24, 57**. Enforced by `scripts/docs-claims.sh`, which fails the build when this cell and that Status column disagree, in either direction. |
| What needs a founder ruling? | [`docs/DECISION_PACK.md`](docs/DECISION_PACK.md) — D1–D8, **all eight taken**. **taken: D1 D2 D3 D4 D5 D6 D7 D8** |
| What exists today? | [`docs/IMPLEMENTATION_STATUS.md`](docs/IMPLEMENTATION_STATUS.md) |
| How is this made robust? | [`docs/ENGINEERING_METHOD.md`](docs/ENGINEERING_METHOD.md) — the techniques, and the bug behind each |
| What is still ahead? | **this file** |

Nothing here is marked CLOSED. Implemented-and-verified is where engineering
stops; closure is the owner's call.

---

## Open in the code

| # | Item | State in the code | Waits on |
|---|---|---|---|
| 1 | **The VS Code extension stores text the user did not type as a turn of the conversation** (OPEN_ITEMS **57**) | Two places. (a) Local command output (`/help`, `/git`, `/model` and the rest) is pushed onto the transcript as an assistant turn and re-sent with every later question (`replyLocal`, `clients/vscode/src/chatPanel.ts`). The terminal fixed its half in item 53, and the daemon side of that fix is there for the extension to use. (b) The editor-state block is stored as part of the user's turn. Its growth was contained on the client on 2026-10-23, but it is still stored, so it still shows up in saved-chat titles and is still read by `/compact` | (a) a go-ahead to change the extension; (b) a daemon change first, because the daemon presents every attachment as a terminal command the user ran |
| 2 | **The audit log records the decision, not the effect** (OPEN_ITEMS **24**) | `toolaudit` records which tool ran, its arguments and whether it was approved. After an incident there is no way to tell what a `sandbox_exec` run changed | A design |
| 3 | **Delete, move or rename a file** | Does not exist. An edit block carries a path, a search and a replacement and nothing else (`EditBlockWire`, `protocol/protocol.go`). `move_file` and `delete_file` appear only as candidate tools in `daemon/toolmenu_eval_test.go` | A go-ahead on the 2026-10-08 plan |
| 4 | **The `/team` Coder cannot run a build or a test** | Its tool list has no `sandbox_exec` (`roleCoder`, `daemon/roles.go`); only the Tester role has it. Measured in Round 15 (2026-12-13, [`docs/TEAM_ROUNDS.md`](docs/TEAM_ROUNDS.md)): it asked for a command 21 times in 7 of 10 trials, and lost one task to a build error it could not see | A decision to give it `sandbox_exec`, then a re-run |
| 5 | **The secret-name rule refuses some of this repository's own source files** | It matches on the file's name alone (`MatchesSecretName`, `editapply/secret.go`) | A decision to loosen it |
| 6 | **The retrieval eval re-embeds the whole repository on every run** | See debt (k) below: designed, not built, and a cross-machine question must be settled first | A decision on the cache's mixing hazard |
| 7 | **errcheck runs as a ratchet, not a gate** | See debt (j) below. Current ceilings, from `scripts/errcheck-ceilings.txt`: `daemon` 87, `proxy` 25, `editapply` 9, `helper` 4, `protocol` 0, `clients/tui` 0 | A triage pass |
| 8 | **`daemon/edit_eval_test.go` has four cases, one short of its target of five** | Case `2ee3545` is excluded because it no longer reverts cleanly against the current tree | Resolving that revert, or a clean fifth defect-fix commit |

## Outside the code

- **Paid evaluations.** OPEN_ITEMS §4 items 28–30 (the production system-prompt
  delta, `search_code` in a live loop, the default-model evaluation) need real
  model spend. They run on the owner's key, so each run is asked for first.
- **The manual TUI session** in
  [`docs/TUI_PRODUCTION_READINESS_2026-09-04.md`](docs/TUI_PRODUCTION_READINESS_2026-09-04.md)
  was written and never handed to a tester.
- **The hosted proxy** answered 404 "Application not found" when probed on
  2026-10-12. Not re-probed since. Using your own key does not depend on it.
- **Per-model ZDR live verification** for the managed proxy's models beyond
  `deepseek-v4-flash`. Parked: it is blocked on OpenRouter, and it matters only
  for the managed proxy. The enforcement is per-request and fail-closed
  whatever the model, so what is missing is confirmation, not protection.
- **The pilot** (E7): 10–25 outside users. Nobody outside the project has used
  the product as a pilot user yet.

## Ideas, not scheduled

Each was deferred on purpose. None has a design, and none blocks anything.

- **Ghost text** (fast completions as you type). `models.json` names a model for
  the `ghost_text` tier, with `"active": false`. The <400 ms first-token target
  belongs to this tier, not to chat, and has never been measured.
- **A terminal error interceptor** for the VS Code extension. Not started.
- **VS Code remote hosts** (Remote-SSH, WSL, dev containers). The extension
  finds the daemon through a local lockfile, which a remote extension host
  cannot see.
- **A `session_search` tool** that lets the model search its own past
  apply/backup runs. Deferred until there is a concrete need.

## Hygiene

- **Never screenshot `.env`, and keep keys off screen.** A key has been exposed
  in screenshots more than once; rotate as routine.
- **`api_keys.key_prefix` is not unique — target rows by `id`.** It is the first
  8 characters of the raw key, so scripts that derive it from a fixed literal
  collide across runs. Use `id=eq.<uuid>`, never `key_prefix=like.<prefix>*`.
- **Rebuild the affected binaries after a change** (daemon, TUI, extension);
  source and binary drift, especially when a change spans modules.

## Old labels

Code comments and older documents refer to items by labels from the previous
version of this file: tiers B1–B4 and E1–E7, b1–b9, L4–L7, and debts (a)–(i).
Those are all closed or described in
[`docs/ARCHIVE/BACKLOG_2026-12.md`](docs/ARCHIVE/BACKLOG_2026-12.md), and the
older ones in [`docs/ARCHIVE/BACKLOG_2026-07.md`](docs/ARCHIVE/BACKLOG_2026-07.md).
B3, the Apple enrolment that `scripts/release-targets.txt` cites, is in the
2026-12 archive. Debts (j) and (k) are still open and are below.

---

## Known deferred debts

These two are carried over word for word from the previous version, because code
comments point at them (`daemon/evalcorpus_test.go` at (k), `scripts/lint.sh` at
(j)).

### (k) The eval is self-referential, so its corpus grows with the product — CLOSED AS A DESIGN, OPEN AS A COST

**The design half is done.** `TestRerankEvalRetrievalRanking` gated one number,
DELIVERED recall, which goes red for two unrelated reasons: the ranker got
worse, or the corpus outgrew the character budget. It could not say which, and
on 2026-08-30 it said "retrieval regression" when it meant "the repository grew
by about a module" — delivered fell 39→36 while retrieval *improved* over the
same period. Because this eval indexes **this repository**, that is not a
one-off; every commit enlarges the haystack, so budget pressure rises
monotonically whatever the ranker does, and a fixed floor will keep meeting it.

The floor is now three gates, each answering one question, measured as a
controlled pair on one tree:

| | budget 24000 | budget 32000 |
|---|---|---|
| RETRIEVED (`evalChunkRetrievedFloor`, ranker) | 32/49 | 32/49 |
| BUDGETED OUT (`evalBudgetedOutCeiling`, budget) | 4 | 1 |
| DELIVERED (`evalChunkRecallFloor`, outcome) | 35/49 | 41/49 |

Retrieved is **identical** across the arms and delivered moves by six queries.
That is the argument for the split, measured rather than asserted. A red run now
names its own cause, and corpus growth arrives as a budget number with a list of
remedies instead of as an unexplained recall drop.

**What was deliberately not done:** making the budget a function of corpus size.
Tempting, and wrong for the product — a user with a large repository does not get
a larger model context window, so the eval would go green by measuring a
configuration that never ships.

**The cost half is still open.** ~95% of the eval's wall clock is embedding
~4,700 chunks with the real BGE model. Building once per process instead of once
per test removes one of the two whole-repo builds in the scheduled job, and five
of the six a full `-tags eval` run does — but the remaining build is still ~7
minutes and is repeated in full on every CI run, for a corpus that typically
changes by well under 1% between runs.

The fix, designed and not built: **content-addressed memoisation of embeddings**
— cache `vector` under `sha256(model stamp ‖ chunker version ‖ the exact embed
text)`, restore it with `actions/cache`, and re-embed only the chunks whose text
actually changed. `.github/workflows/retrieval-eval.yml` rejects caching *the
model* on the grounds that "a cache key that goes stale against a model change
would fail by quietly measuring the wrong embedder", and that objection is
correct and is answered by construction here: the model identity is *inside*
every entry's key, so a stale entry cannot be produced — a changed model changes
every key and the cache simply misses. Not built in this pass because it is a
silent-wrong-answer risk if the key is got wrong, and it wants its own neuter
matrix rather than a corner of a cost investigation.

**Correction, 2026-08-31 — that key is machine-blind, and the machine turns out
to matter.** "A stale entry cannot be produced" holds for the *model* and not for
the *hardware*. Two CI runners on 2026-08-30 embedded a byte-identical corpus to
vectors differing in the third and fourth decimal, enough to reorder near-ties
and move the locate eval by three queries; the intra-op thread count has since
been ruled out as the cause (`TestEmbeddingVariesWithThreadCount`), leaving the
CPU's own kernels. A cache filled by runner A and read by runner B would
therefore hand back vectors that runner B would not have computed, and a
partially-warm cache would mix both inside one index. Nothing above accounts for
that, and it must be settled before the cache is built.

**And the same fact is an argument FOR building it.** A cache that hits makes the
eval *more* stable across machines, not less: the vectors come from the cache
rather than from whichever CPU the job landed on, so the per-run hardware lottery
becomes a per-fill one. That is a benefit beyond cost, and it is worth weighing
against the mixing hazard rather than treating the hazard as decisive.

### (j) errcheck adoption — deferred from P3.5 with a measured reason

> **STALE, corrected 2026-08-31.** The paragraph below says errcheck "is NOT
> wired up". It is: `make check` runs it through `scripts/errcheck-ceiling.sh`
> against per-module ceilings in `scripts/errcheck-ceilings.txt`, and every
> module currently reports *at ceiling*. What follows is the reasoning for why
> it was adopted as a **ceiling ratchet** rather than a zero-findings gate — that
> reasoning is still correct, and it is the resolution of the problem described
> below, not a deferral of it. Found while checking a different claim; nothing
> machine-checks this entry, which is the same gap that let items 20-25 sit
> outside the register.

Phase 3.5 adopted `staticcheck`, `ineffassign` and `bodyclose` as hard CI gates
(`scripts/lint.sh`, commit `9abc815`). **`errcheck` was named in the same item and
is NOT wired up**, deliberately, and this entry exists so that is a decision on
record rather than something rediscovered later as an oversight.

Measured on this tree: **329 findings, 157 outside tests.** The distribution is
the problem — the top callees are `os.Remove` (17), `fmt.Fprintf` (13),
`db.Close` (10), `conn.Close` (9), `resp.Body.Close` (7): cleanup-path closes and
writes to stdout/stderr. After an exclusion list covering the conventional cases,
**~60 remain**, still dominated by `defer x.Close()` on concrete types and
`enc.Encode` on a socket write whose error genuinely cannot be acted on because
the peer is already gone.

Turning that green means either ~60 `_ =` assignments — noise that makes a real
unchecked error *harder* to spot, which is the opposite of the point — or an
exclusion list long enough that the gate becomes arbitrary. It is a deliberate
triage pass over 60 call sites with its own judgement calls, not something to
bolt onto a CI-wiring commit.

**To close:** triage the ~60 non-excluded sites, decide per site between handling
the error, `_ =` with a reason, or an exclusion entry, then wire `errcheck` into
`scripts/lint.sh` alongside the other three. Until then the three adopted tools
are hard gates, which is worth more than four adopted softly — this repo has
already learned that a check nobody must pass is a check that drifts.

> **UPDATE 2026-07-31 — the deferral was right, and it was also unguarded.**
>
> Re-measured on `perf/latency-baseline`: **365 findings, 170 outside tests**, against
> the 329 / 157 recorded above. **Thirty-six new unchecked errors arrived in two weeks**,
> for exactly the reason this entry gives for not adopting: nothing was watching.
>
> The entry posed this as adopt-or-defer. There is a third option, and it is the one
> this repo already invented for coverage: **ratchet it.**
> [`scripts/errcheck-ceiling.sh`](scripts/errcheck-ceiling.sh) +
> [`scripts/errcheck-ceilings.txt`](scripts/errcheck-ceilings.txt) grandfather the
> current per-module counts and fail the build on growth — no triage required to start,
> and the drift stops today. It runs in CI's lint job and in `make check`, fails closed
> on a module with no recorded ceiling, and **fails when a count DROPS** too, so a
> slackened ratchet is reported rather than silently tolerated.
>
> Non-test only (`-ignoretests`), deliberately: an unchecked error in a test is a real
> problem but a different one, and sharing a budget would let each hide behind the
> other. Current ceilings — `daemon` 112, `proxy` 25, `editapply` 12, `helper` 11,
> `clients/tui` 10, `protocol` 0.
>
> **The triage above is still the way to close (j).** This does not do it; it stops the
> problem getting worse while it waits, and turns "we decided not to" into something a
> build can enforce. The classification is also sharper now: of the 170, ~91 are the
> conventional ignorables (40 `Close`, 23 `Fprint*`, 17 `os.Remove`, 7 `fset.Parse`,
> 4 `io.Copy` drains). The genuinely interesting residue is **15 `enc.Encode` socket
> writes and 4 `w.Write`** — a failed response encode means the peer never got the
> answer, and today that is silent. That is where triage should start.
