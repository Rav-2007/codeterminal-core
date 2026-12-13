# Retrieval eval — the series

**One line per run of `TestRerankEvalRetrievalRanking`. Appended by hand.**

Every other number this project records is a point measurement of a date. This one
is deliberately a *series*, because the thing it tracks only exists as a slope.

## Why a slope

This eval indexes **this repository**. The corpus is the product, so the haystack
grows with every commit while `defaultContextBudgetChars` does not. Budget
pressure therefore rises monotonically whatever the ranker does, and a fixed
DELIVERED floor will keep meeting corpus growth — not as a hypothesis, but as
something already observed twice.

A single red run cannot distinguish "retrieval regressed" from "the repository
got bigger". Three gates were split apart on 2026-08-30 so that a red run names
its own cause; this file is the other half of that, and answers the question the
gates cannot: **how fast is it moving, and since when.**

## Why by hand

The eval prints an `EVALTREND` line on every run — grep a job log for it. It is
not appended here automatically, because a CI job that commits to its own
repository re-triggers itself, and in an eval whose corpus *is* that repository,
each such commit would also enlarge the haystack it is measuring. An instrument
that perturbs its own subject on every reading is worse than one somebody has to
copy a line into.

So: at a checkpoint, or after any run that moved a number, paste the line.

## The series

| date | commit | runner | chunks | files | semantic | retrieved | budgeted out | delivered | fingerprint | result |
|---|---|---|---|---|---|---|---|---|---|---|
| 2026-08-30 | `3ada6ea` | branch | 4757 | 558 | 35/49 | 34/49 | 1 | 41/49 | *not recorded* | **RED** — `semanticOnlyCount > hybridCount`, a gate with no slack |
| 2026-08-30 | `3ada6ea` | main | 4757 | 558 | 32/49 | 33/49 | 0 | 42/49 | *not recorded* | green |
| 2026-08-30 | `44a2ed9` | branch | 4771 | 560 | 31/49 | 33/49 | 1 | 39/49 | *not recorded* | green |
| 2026-08-30 | `44a2ed9` | main | 4771 | 560 | 31/49 | 33/49 | 1 | 39/49 | *not recorded* | green |
| 2026-09-21 | `c0f3a0d` | main | 6194 | 696 | 31/49 | 33/49 | 2 | 38/49 | `0f3838c92c6738c9` | green — first run after the `codeterminal` -> `mochiii` rename, run `35594537792` |
| 2026-10-02 | `fe0fd00` | branch | 7664 | 1056 | 27/49 | 30/49 | 2 | 35/49 | `164ac48ac3fcdabd` | **RED** — run `37032917525`; see below |
| 2026-10-02 | `fe0fd00` | local (i5, 16 threads) | 7664 | 1056 | 26/49 | 30/49 | 1 | 37/49 | `f1709c05a37bad71` | green — the same tree, exported from git; see below |
| 2026-10-02 | `61d445d` | branch | 7665 | 1056 | 27/49 | 31/49 | 2 | 37/49 | `f1f421e0ced8d632` | green — run `37039395233`; **36/49 before ground-truth corrections**, so a pass on the floor, not above it |
| 2026-10-03 | `6859e3b` | local (i5, 16 threads) | 7665 | 1057 | 26/49 | 31/49 | 2 | 37/49 | `334634b76584a870` | green — the pre-registered baseline; held-out set 21 retrieved / **23/28** delivered |
| 2026-10-03 | `0d0ca5b` | local | 7701 | 1061 | 28/49 | 31/49 | 2 | 36/49 | `643086c59da2e912` | **RED, and not used** — a comment in `lexicalstore.go` quoted locate q29 verbatim (caught by evalguard, fixed in `2c5cbda`) |
| 2026-10-03 | `2c5cbda` | local | 7702 | 1061 | 27/49 | 31/49 | 2 | 36/49 | `1652bf796196b224` | **RED** at 73.5% — old defaults on a corpus the round's own code had grown; the decision sweep ran on this build (below); held-out 22 / 23 |
| 2026-10-03 | `3e74e4a` | local | 7718 | 1062 | 26/49 | 32/49 | **0** | **41/49** | `7afa9f886f31a9b4` | green — path column at weight 8 + two-pass packing; 38/49 before corrections; held-out 21 / **24/28** |
| 2026-10-03 | `9bae0ef` | branch | 7718 | 1062 | 27/49 | 32/49 | **0** | **41/49** | `44feda9b9902d224` | green — run `37105002648`; the same 41, 32 and 0 as the local run on different vectors, where the same code once split 35 against 37 across the floor; held-out 21 / **24/28** |
| 2026-10-04 | `f89e8d2` | local (i5, 16 threads) | 7725 | 1065 | 27/49 | 32/49 | **0** | **41/49** | `97e52a8f30ca6a2b` | green — the outside-repository round's baseline; held-out 21 / **24/28**; outside repositories 32/40 + 14/20 (below) |
| 2026-10-04 | `278bd47` | local | 7751 | 1067 | 26/49 | 33/49 | **0** | **42/49** | `e7b516ab5930bc71` | green — the round's three levers built and OFF; +1 is the round's own code growing the corpus; the sweep ran on this build (below); held-out 20 / **24/28** |
| 2026-10-04 | `849aaa1` | branch | 7752 | 1067 | 27/49 | 33/49 | **0** | **41/49** | `1015cf68d15dc6a9` | green — run `37185788657`; one fewer than the local 42 on the same code, both above the floor; held-out 21 / **24/28** |
| 2026-10-04 | `f803e6c` | local | 7806 | 1072 | 26/49 | 33/49 | **0** | **41/49** | `c168a6d50eb59e7e` | green — the confirmation round's build (below); held-out 21 / **24/28**; outside 32/40 + 14/20, fresh **53/60** |
| 2026-10-04 | `f6dd912` | branch | 7810 | 1072 | 26/49 | 32/49 | **0** | 39/49 | `cda9c24403eb18b7` | green — run `37198207208`; two below the local 41 on `f803e6c`, on a corpus this round's own code grew (the e2e suite, the cross-encoder); 2.25 above the floor; held-out 21 / **24/28** |
| 2026-10-04 | `616f2e5` | branch | 7812 | 1072 | 26/49 | 31/49 | **0** | 37/49 | `09bd7edc83663b75` | green by 0.25 — run `37199612908`. Two chunks changed since `f6dd912` (helper test code) and it fell 39 -> 37, so runner variance is part of it; across the day CI went 41 -> 39 -> 37 as this campaign's suites grew the corpus. New misses against `849aaa1`: q11, q19, q22, q36. The headroom of 2026-10-03 is gone again; held-out 21 / **24/28** |
| 2026-10-08 | `1a184fb` | local (i5, 16 threads) | 8176 | 1094 | 26/49 | 32/49 | **0** | 39/49 | `f625c5cc7bbe08cb` | green — the baseline for the helper change (below), a git export of the commit; held-out 21 / **24/28** |
| 2026-10-08 | `1a184fb` + helper | local | 8176 | 1094 | 28/49 | 32/49 | **0** | 39/49 | `f7abdf718f953ff7` | green — the same export, embedded one text per inference (below); held-out 21 / **24/28** |
| 2026-10-08 | `4e8a399` | branch | 8324 | 1109 | 27/49 | 30/49 | **0** | 38/49 | `f27620be3ed83758` | green — run `37779883135`, the first CI run on the one-text-per-inference helper, over a corpus that day's own code grew by 148 chunks; **retrieved is 0.1 above its floor**; held-out 22 / **24/28** |
| 2026-10-15 | `9e9a3b8` | main | 9800 | 1252 | 26/49 | 30/49 | **0** | 40/49 | `83194293b728af7f` | green — run `38708403225`, on the floor exactly; the last run before 25 commits that touched no retrieval path and so ran nothing |
| 2026-10-16 | `dac2f6c` | main (dispatch) | 10210 | 1296 | 27/49 | **29/49** | **0** | 39/49 | `e79a37c836833fa1` | **RED** — run `38913534747`; q13 lost its chunk (c3dc5ea moved its answer line from 930 to 949, out of an overlap) and q21 its delivery; no retrieval code changed |
| 2026-10-17 | `c338103` | main | 10390 | 1312 | 26/49 | **29/49** | **0** | 39/49 | `b12c939f245a1995` | **RED** — run `39016906190`, `single` mode; the same 29 the PR runs measured against it (no question changed). Floor recalibrated to 55% the same day, see below |

Floors in force across every row until 2026-10-17: DELIVERED ≥ 75% (36.75/49),
RETRIEVED ≥ 61% (29.9/49), budgeted out ≤ 4. **From 2026-10-17, RETRIEVED ≥ 55%
(26.95/49)**, recalibrated on the last row's corpus with the same measured-minus-two
rule; `evalChunkRetrievedFloor`'s comment in `daemon/rerank_eval_test.go` gives the
two reasons it hides nothing. Since `c338103` every PR is also judged against its
own base on one runner (`scripts/eval-delta.sh`), so a loss now shows on the PR that
caused it, and this table's absolute numbers are the drift record, not the gate.

**Open, and research rather than a fix: raising RETRIEVED back.** The first case is
query 13, the question about where a turn's step ceiling stops the loop, at
`dac2f6c`. Its answer chunk,
agentloop.go 931-970, ranks below the top ten. The chunks either side of it rank 2nd
and 3rd, and both hold none of the answer line. One lever not yet measured is to
boost a chunk whose two neighbours both rank in the top three. It must be
pre-registered and A/B-measured like every lever in this file; cap, sum, interleave,
pool depth, the cross-encoder and AST chunks all measured worse.

### What these four rows already show

**The two `3ada6ea` rows are the same commit and the same corpus**, byte for byte,
and they are three queries apart on semantic-only. 308 of 400 compared per-chunk
score lines differed in the third and fourth decimal. That is the machine, not the
code — and it is why the fingerprint column exists from here on. The four seeded
rows say *not recorded* because they predate it; that is a gap in the record, not
a value of zero.

**The two `44a2ed9` rows are identical to each other** — 995 of 995 score lines
agreed. So the divergence is **intermittent**, and a green pair is not evidence
that it has gone away.

**Delivered fell 41–42 → 39 between the two commits**, on a corpus that grew 0.3%
(4757 → 4771 chunks) because that commit added two test files. Retrieved
*improved* over the same step, 33 from 32. That is the gate split working exactly
as designed: the ranker got no worse and the outcome did, because the budget is
fixed and the haystack is not.

**Headroom at the last row is two queries.** 39 against a floor of 36.75, with a
measured sensitivity of roughly 2–3 queries per 0.3% of corpus. Another commit of
that size meets the floor.

## Reading a new row

- **Delivered down, retrieved flat or up, budgeted-out up** → corpus growth. The
  remedies, in order: pack the budget better, narrow expansion, or raise
  `defaultContextBudgetChars` and price the CI cost. Raising the floor is not one
  of them.
- **Retrieved down** → a ranking or indexing change. The budget cannot move this
  number.
- **Numbers moved, fingerprint changed, corpus identical** → the runner. Check the
  `Record what machine this ran on` step in the same job before touching anything.
- **Fingerprint identical, numbers moved** → real. Something in the code did it.

### 2026-09-21 — the rename did not move retrieval; the corpus did

`semantic=31` and `retrieved=33` are **identical** to the `44a2ed9` baseline,
digit for digit, across a change that renamed the vector collection
(`codeterminal-chunks` -> `mochiii-chunks`) and the model cache path. Retrieval
is untouched.

`delivered` fell 39 -> 38 and `budgeted_out` rose 1 -> 2, on a corpus that grew
**4771 -> 6194 chunks and 560 -> 696 files** in the three weeks since that
baseline. The loss is at the BUDGET stage, not the retrieval stage: one more
chunk was squeezed out of the same 32,000-char budget by a bigger corpus.

Worth naming because it is a cost nobody bills: **documentation dilutes
retrieval.** Some of those 1,423 new chunks are the readiness report and the
findings written the same day. Each document added to this repository competes
with code for the prompt budget, and this table is where that shows up.

### 2026-10-02 — the headroom is gone, and the runner now decides

**The same commit, the same corpus (7664 chunks, 1056 files), two machines, two
verdicts**: 35/49 on the CI runner, 37/49 here, fingerprints `164ac48a` and
`f1709c05`. The `3ada6ea` rows already showed the machine moving numbers by a few
queries; what is new is that the floor (36.75) now sits between the two, so a red
or green run on this corpus says more about the runner than the code.

**What took the headroom**: the corpus grew **6194 -> 7664 chunks, 696 -> 1056
files** (+24%) in eleven days — the long-task engine, its tests and fixtures, and
the documents written alongside — and **retrieval**, not the budget, absorbed it:
semantic 31 -> 26-27, retrieved 33 -> 30, budgeted out unchanged at 1-2. The
queries lost (q13, q22, q25, q30, q45) are each answered by a file this branch
grew, whose answer chunk now competes with more of its own neighbours
(`agentloop.go`, `mcpbuiltin.go`, `orchestrator.go`) or by new code on the same
subject.

**The delivery sweep on the local index** (`TestDeliveryPolicySweep`, same tree):
the shipped policy is the best arm at 37/49 and 29,837 mean chars, and **no budget
helps** — 36,000 chars also delivers 37. Three cheaper arms tie it (`+-1 top5` at
28,000: 37/49 on 23,188 chars, 22% fewer), which is worth a measured look and not
a switch: a tie inside the runner's noise is not evidence.

**One correction, made by the rule in `supersededGroundTruth`**: q40 ("how does
the daemon count tokens it has spent in a turn") declared `counters.go`, which has
never counted tokens — the word appears nowhere in it. The per-turn tally is
`usage.go`'s `usageTally`, added with `/usage`. The pre-correction number keeps
being printed.

**Not done, deliberately**: moving the floor. Restoring the headroom means making
retrieval rank the answer chunk above its own file's neighbours again, which is
retrieval work with its own measurement, not a change to the gate.


## Pre-registered 2026-10-03: the keyword-tier round

Written before any run of what it describes, so the result can be checked
against it rather than explained after it.

**The diagnosis it rests on.** In the three saved runs, the fused top ten
splits 255 slots from the meaning tier and 235 from the keyword tier, and a
keyword slot holds an answer chunk 6% of the time against 10%. The keyword query
ORs raw substrings of every non-stopword word: the file path is not searchable
(the meaning tier embeds it, and that was worth seven of its queries), nothing
handles inflection ("iterating" never meets `Iterations`), and only 31 words are
stopped. Separately, delivery widens hits to their declarations in rank order
before the budget applies, so junk at ranks 1-3 can spend the budget a
retrieved answer needed: q45 is retrieved at rank 4 and dropped.

**The levers.** (1) The file path as a searchable column of the keyword index,
weighted in BM25. (2) A query builder with general-English filler stopwords and
light suffix stripping of plain lowercase words, leaving identifiers alone.
(3) Delivery that places every retrieved hit before widening any of them.

**A second query set.** 28 questions in `daemon/heldout_eval_test.go`, written
before any of the above was run against them, about code none of the 49 ask
about, held out of the index, quoted nowhere else, and never used to choose. The
eval prints them as an `EVALHELDOUT` line beside `EVALTREND`.

**The rule.** An arm ships only if DELIVERED on the 49 rises by at least 2 over
the shipped row, DELIVERED on the held-out set does not fall, no shape of the 49
falls by more than 1, it was measured inside one index build, and each lever in a
combination does no harm on either set by itself.

**The prediction.** An offline replica of the retrieval stage (it agrees with
the real runs on 48 of 49 queries, and 49 of 49 on the older tree) puts
RETRIEVED at 31 -> 35 on today's corpus for levers (1)+(2) at path weight 4,
gaining q13, q18, q22 and q29 and losing none, on both runners' vectors. On
the 2026-09-21 corpus the same arm is +3 -2. Delivery is not replicated, so
lever (3) carries no prediction beyond its mechanism: "budgeted out" should
reach zero.

### 2026-10-03 — the keyword-tier round: what the rule decided

**The decision run** (`TestKeywordAndPackingSweep` on `2c5cbda`, one index build,
both query sets), against the shipped row of 36/49 delivered and 23/28 held-out:

| arm | retrieved | DELIVERED | held-out | lost |
|---|---|---|---|---|
| path weight 8 | 34/49 | **42/49** | **24/28** | none, on either set |
| path weight 8, two-pass | 34/49 | 42/49 | 24/28 | none |
| path weight 4 | 34/49 | 41/49 | 24/28 | none |
| two-pass alone | 31/49 | 38/49 | 24/28 | none |
| path 4 + filler + stem | 35/49 | 40/49 | 23/28 | q25, a held-out answer |

**The prediction held where it was made, and the rule overruled it anyway.** The
offline replica put levers (1)+(2) at 35 retrieved, and the run measured 35. But
the rule gates on DELIVERED, and the arm that won retrieval lost delivery: stemming
and filler words, added to the path column, cost q25 on the 49 and an answer on the
held-out set. Retrieval is not what reaches the model. They stay in the code,
switched off, so a later sweep can ask again.

**Shipped (`3e74e4a`): the path column at weight 8, and two-pass packing.** Two-pass
ties path 8 alone on both sets. It ships for the property the pre-registration
predicted: a retrieved hit can no longer be lost to the budget, and "budgeted out"
went 2 -> 0 on the final tree.

**On the final tree** the gated number is 41/49 against a floor of 36.75: four
queries of headroom where there were none. The held-out set went 23 -> 24 and lost
nothing. The decision run predicted 42; the one-query gap is corpus drift from the
commits after it, which is the reason the decision was taken inside one build. The
floor stays where it is.

**Two notes on the instrument.** The `0d0ca5b` row carried an answer-key leak, and
its numbers are not used. The final run's sweep also labelled its reference row
"one-pass" after the default had become two-pass. That was fixed in the next commit,
and the decision run predates the change.

## Pre-registered 2026-10-04: outside repositories

Written before any model run against them, for the same reason as the section
above.

**Why.** Every number above is this repository, in Go, scored by the eval it
tunes. Three choices in the pipeline are visibly Go-shaped and invisible to that
eval: test files are recognised only as `_test.go`; the setup-file down-weight
names only Go files; and constructs are found at column zero, where Go puts its
methods and Java, Python, Rust and TypeScript do not -- so a hit inside a Java or
Python class widens to ±1 neighbour, not to its method.

**The instrument.** `TestExternalRepoRetrieval` runs the production pipeline
over four public repositories, pinned in `daemon/testdata/evalrepos/repos.txt`
and fetched by `scripts/fetch-eval-repos.sh` (never committed): pallets/flask
(Python, `d73fa1c`), honojs/hono (TypeScript, `08a023c`), BurntSushi/ripgrep
(Rust, `3fce3b5`), google/gson (Java, `854c825`) -- 9,439 chunks. Fifteen
questions each, chunk-level anchors resolved by `TestExternalEvalGroundTruth`;
every third question by position is held out (40 tuning, 20 held-out). Printed
as `EVALEXTERNAL` lines. Not gated, not in CI.

**The levers.** Each a policy field, off until the rule passes. (L1) Test files
beyond Go, recognised from the path at ranking time: `test_*.py`, `*_test.py`,
`*.test.*` and `*.spec.*` for ts/tsx/js/jsx, `*Test.java`, `*Tests.java`, and
paths under `tests/`, `test/`, `__tests__/`, `src/test/`. (L2) When the
enclosing top-level construct is over the cap, widen to the innermost enclosing
function or method found by indentation, counting declaration lines only, before
falling back to ±1. (L3) The setup-file down-weight for `main`/`setup`/
`config`/`init` with any code extension. Any lever the baseline's misses point
to is added here, before the sweep runs.

**The rule.** An arm ships only if, inside one process (one build per corpus):
outside tuning DELIVERED rises by at least 3 of 40 over the shipped row; outside
held-out DELIVERED does not fall; in-repo DELIVERED on the 49 and on the 28 does
not fall; no outside repository falls by more than 1; and each lever does no
harm by itself on any of the four sets.

**The baseline, and what it adds to the menu** (`f89e8d2`, recorded before the
sweep ran). Outside repositories at shipped defaults: DELIVERED 32/40 tuning and
14/20 held-out (46/60, 77% -- this repository's own is 84%); RETRIEVED 25/40 and
12/20. Per repository, tuning+held-out: flask 13, hono 12, ripgrep 10, gson 11 of
15. Retrieval took 14-40 ms at the median, 20-91 ms at p95. Of the 14 misses, none
was budgeted out; 6 never had the answer's file in the top ten; 8 had the right
file and the wrong part of it. Test files crowd the top ten in 5 of them (hono,
gson), all named by conventions only L1 recognises. Nothing points past L1-L3, so
the menu stands as written. Two findings that are not levers: flask's `uv.lock`
is indexed (a lockfile the noise list does not name), and `.mts` is not a code
extension.

### 2026-10-04 — outside repositories: what the rule decided

`TestExternalLeverSweep` on `278bd47`, one build per corpus, DELIVERED on all
four sets. The shipped row reproduces `EVALTREND` (42), `EVALHELDOUT` (24) and
`EVALEXTERNAL` (32 and 14) from the same process.

| arm | in-repo 49 | in-repo 28 | outside 40 | outside 20 | per repository, of 15 | rule |
|---|---|---|---|---|---|---|
| SHIPPED | 42 | 24 | 32 | 14 | flask 13, hono 12, ripgrep 10, gson 11 | — |
| L1 tests beyond Go | 42 | 24 | **34** | **16** | flask 14, gson 14 | fails: +2 where +3 was asked |
| L2 widen to the method | 41 | 24 | 32 | 16 | flask 14, gson 12 | fails: in-repo −1 (q22) |
| L3 setup files beyond Go | 42 | 24 | 32 | 14 | unchanged | inert |
| L1+L2 | 41 | 24 | 34 | 17 | flask 15, gson 14 | fails |
| L1+L3 | 42 | 24 | 34 | 16 | flask 14, gson 14 | fails |
| L2+L3 | 41 | 24 | 32 | 16 | flask 14, gson 12 | fails |
| L1+L2+L3 | 41 | 24 | 34 | 17 | flask 15, gson 14 | fails |

**Nothing ships.** The levers stay in the code, off, with these numbers at
their definitions.

**L1 is the near miss.** Four gains -- a Flask held-out question and three Gson
questions (two tuning, one held-out) -- each one a case where Python or Java test
files had been holding top-ten slots over the code they test. It loses nothing on
any of the 137 questions. The bar was +3 on the outside tuning set and it reached
+2; the bar was written before the run, so +2 is a fail, and the honest next step
is fresh questions, not a lower bar.

**L2's in-repo loss is a budget trade inside Go.** Locate q22 is delivered only
by widening its rank-9 hit. A rank-6 hit sits in a 329-line Go function, just over
the 300-line cap, and L2 now widens it to a 132-line inner block first, spending
what q22 needed. Go's methods are already at column zero, so L2 limited to the
class-based languages is the obvious variant -- and, chosen after this run, it
must be pre-registered and measured on fresh questions before it can count.

**L3 changes nothing anywhere.** Not a tie-break moved. A candidate for deletion.

**hono and ripgrep are untouched by every lever.** Their eight misses are all
ranking misses: the answer's chunk is not in the top ten, and in four of them its
file is not either. In the other four the file is there but the hit sits in a
different function from the answer, and widening only ever reaches the construct
around a hit. No class weight or widening reaches these; a reranker might, and
this instrument is what would show it.


## Pre-registered 2026-10-04: the confirmation round

Written before any run of what it describes, after the first outside sweep
(above) chose nothing.

**Fresh questions, scored once and never used to choose.** 60 in
`freshEvalQuestions`: 20 each from two newly pinned repositories that no earlier
question touches -- encode/httpx (Python, `b5addb6`) and square/javapoet (Java,
`b9017a9`) -- and 5 new ones for each of flask, hono, ripgrep and gson. Written
the way the first 60 were (answers located first, plain-language questions in a
user's words, agent-shaped ones with identifiers); all 60 anchors resolve in
`TestExternalEvalGroundTruth`. 11,059 chunks across the six repositories.

**The arms.**

- **L1** again, unchanged: test files beyond Go.
- **L2c**, defined from the first round's q22 diagnosis before any fresh data:
  widening to the method inside an oversized construct, for every code file
  except Go (`expandPolicy.NestedSkipGo`). Go puts its methods at column zero,
  where the top-level heuristic already finds them.
- **L1+L2c.**
- **A cross-encoder, measure only.** ms-marco-MiniLM-L-6-v2 (int8 ONNX, 23 MB,
  Apache-2.0, pinned to revision `a091443`), run in the helper; its
  tokenizer.json is byte-identical to BGE's. Three arms: re-order the top 20 by
  its score; re-order the top 30; RRF-blend its rank with today's over the top
  30. Latency is the first scoring of each question's top 30.
- **Reference rows, not judged:** the first round's L2 (Go included), and
  L1+L2c with the blended cross-encoder.

**The rules.** One process, one build per corpus, five sets: in-repo 49 and 28,
outside 40 and 20, fresh 60.

- **A lever ships** only if fresh DELIVERED is at least the shipped row's plus
  2, outside 40+20 and in-repo 49 and 28 are no lower, and no repository falls
  by more than 1 across all its outside questions. A combination must pass the
  same rule.
- **The cross-encoder can only be recommended to the owner, never shipped by
  this round** -- every user would download it. An arm qualifies only if fresh
  rises by at least 3, outside 40+20 by at least 3, in-repo is no lower, and the
  added p95 latency is at most 400 ms on this machine.

### 2026-10-04 — the confirmation round: what the rule decided

`TestExternalLeverSweep` on `f803e6c`, one build per corpus, five sets. The
shipped row reproduces `EVALTREND` (41), `EVALHELDOUT` (24), `EVALEXTERNAL` (32
and 14) and `EVALFRESH` (53) from the same process. A first attempt failed on
harness wiring before any arm was scored (`f803e6c` fixes it); only the shipped
fresh number was visible, and it decides nothing.

| arm | in-repo 49 | in-repo 28 | outside 40 | outside 20 | fresh 60 | rule |
|---|---|---|---|---|---|---|
| SHIPPED | 41 | 24 | 32 | 14 | 53 | — |
| L1 tests beyond Go | 41 | 24 | 34 | 16 | 53 | fails: fresh +0 where +2 was asked |
| L2c nested, no Go | 41 | 24 | 32 | 16 | 52 | fails: fresh −1 |
| L1+L2c | 41 | 24 | 34 | 17 | 52 | fails |
| cross-encoder, top 20 | 35 | 23 | 34 | 13 | 49 | not recommended |
| cross-encoder, top 30 | 34 | 21 | 33 | 15 | 50 | not recommended |
| cross-encoder, blend 30 | 37 | 24 | 33 | 14 | 51 | not recommended |
| *L2, Go included (reference)* | 40 | 24 | 32 | 16 | 52 | — |
| *L1+L2c+blend (reference)* | 37 | 24 | 34 | 17 | 53 | — |

Cross-encoder latency, first scoring of a question's top 30: **1.0 s** at p50
and p95, against a 400 ms bar.

**Nothing ships, and the cross-encoder is not recommended.** It makes retrieval
worse on every in-repo arm -- up to seven questions -- and costs a second per
query. ms-marco-MiniLM was trained on web search passages; on code it reorders
confidently and wrongly. A reranker trained on code would be a new
measurement, and the instrument for it now exists.

**L1 failed a second pre-registered bar,** and the record should say exactly
how: on the fresh questions it changed nothing at all, while on the first
outside set it still gains four and loses none. Across 197 questions it has
never cost an answer. It helps when test files crowd the top ten -- hono and
gson's naming -- and the fresh questions did not provoke that. That is a reason
an owner might choose it on judgment; it is not a pass.

**The fresh set ran easy.** 53/60 at shipped defaults (httpx and javapoet are
small: 1,140 and 480 chunks), so a lever had seven misses to win back. The next
confirmation set should come from larger repositories.

### 2026-10-08 — one text per inference: every vector changed and the score did not

The embedder helper used to pack a whole request into one tensor. That was found
through its memory — a helper watching this repository held 6.0 GB, because one
save of a large file re-embeds all of its chunks in a single request, and the
model's working memory follows the tensor (`helper/onnxembedder.go` has the
table) — but it had a second consequence that belongs in this file: **a chunk's
vector depended on which other chunks shared its inference.** The model is int8
and its quantised layers take their ranges from the whole tensor. Measured on 58
real chunks, the same text embedded together and apart came out as far apart as
cosine 0.994, and a chunk's five nearest neighbours were the same five for only
27 of the 58. So an index held whatever the walk order and the batch size of 40
happened to group, a file added early moved every batch boundary after it, and
documents were embedded differently from queries, which have always been
embedded alone.

The helper now runs one text per inference. Both rows above are the same
exported corpus, built twice, with only the helper's two source files different
(supplied to the eval's own `go build` through a build overlay, so nothing on
disk under the corpus changed):

| | packed requests | one text at a time |
|---|---|---|
| semantic-only | 26/49 | 28/49 |
| retrieved | 32/49 | 32/49 |
| **delivered** | **39/49** | **39/49** |
| file-level | 45/49 | 45/49 |
| held-out, retrieved / delivered | 21 / 24 of 28 | 21 / 24 of 28 |
| embedding the 8,176 chunks | 13m30s | 12m49s |
| helper's resident memory during the build | 3.1 GB | 0.2 GB |

Delivered is 39 both ways with one question changed in each direction (q21
gained, q37 lost); nothing moved on the held-out set. Semantic-only rose by two.
That is the size of change a near-tie reshuffle makes, and it is the answer the
change needed: it was made for memory, and it had to cost nothing here.

**The embedder stamp was not moved.** An index built before this is no worse
than it was: its vectors are the ones it had, and a query is embedded exactly as
before (bit for bit — a query was always alone). It simply stops mixing the two
kinds as files are saved, or all at once at the next `index`. Forcing every user
to rebuild for a difference of this size was not judged worth it; `index` is
there for anyone who wants the uniform index now.

**What this may explain, and what it does not.** `daemon/embeddeterminism_eval_test.go`
records two runners embedding a byte-identical corpus to different vectors,
attributed to the CPU. Batch composition is a second way for vectors to differ,
but not that one: an identical corpus walks and batches identically. Where it
does bite is across COMMITS — the "every commit changes the corpus" noise noted
on 2026-10-03 was partly this, since one added chunk shifted the batch-mates of
every chunk after it. That part is now gone; the rest (new text competing for
the top ten) is not.

### 2026-11-20 — DELIVERED floor recalibrated to 0.67 (33/49)

Main's push eval had been red since 2026-10-26: delivered 39/49 at 9392b31
(2026-10-23), then 36, 35, 36 and 35 at 270fd79 (2026-11-19), against a floor of
36.75. The owner chose to re-baseline it for 1.6.0; the new floor is 33/49, two
below the 35 measured, by the same rule every floor in `rerank_eval_test.go` was set.

| | 2026-10-23 (9392b31) | 2026-11-19 (270fd79) |
|---|---|---|
| chunks / files | 10,762 / 1,370 | 12,139 / 1,555 |
| semantic-only | 25/49 | 24/49 |
| retrieved | 29/49 | 28/49 |
| **delivered** | **39/49** | **35/49** |

**Not the ranker.** No file the eval workflow watches changed in that window
except `daemon/search.go` (the chat history's FTS table, not code search) and
`helper/go.mod`. Queries 37 and 40 were lost for good: the chunk that delivered
each sat at rank 8 or 9 and dropped out of the top ten as chunks from new code
ranked in. Queries 13, 22, 25 and 26 flip from run to run.

**Why the per-PR rule did not stop it.** Six pull requests whose own eval said
NET LOSS were merged: #77, #87, #100, #101, #106 and #110. The eval is not a
required check, so its verdict was advice. None of the six touched retrieval code;
each added code that competes for the same top ten. Winning 37 and 40 back is
ranker or budget work, with these two as its first cases.

### 2026-11-20 — PRE-REGISTERED: gap fill for question 40, and question 37's ground truth

Written before anything below was measured. Results are appended under it
afterwards, whatever they are.

**Question 37 is a ground-truth correction, not a lever.** "How is the
interrupt behaviour of the chat client tested" accepted only the first test in
`clients/tui/interrupt_test.go`. Every test in that file tests interrupt
behaviour, and retrieval was returning three of them while being scored a miss.
The other five tests are now accepted answers. The old number is still printed
on every run (`supersededGroundTruth`, entry 36), so this can never be counted as
a retrieval win, and no floor moves because of it.

**Question 40 gets one lever, GapFill** (`daemon/gapfill.go`; OFF by default).
In two-pass delivery, after every hit is placed and widened, two delivered spans
of one file at most N lines apart are joined with the chunks between them, in
the budget that is left. Three arms, N = 30, 60 and 90, in
`TestExternalLeverSweep` (run with `MOCHIII_SWEEP_ARMS=GAP`), one index build per
corpus.

**The rule.** An arm SHIPS only if all of these hold against SHIPPED on the same
run:

- the 49 tuning questions (in49) gain 2 or more, and lose none;
- the 28 held-out (in28), the 60 outside (ext40 + ext20) and the 60 fresh
  outside questions (fresh60) are each no lower;
- no outside repository is down by more than 1;
- the context delivered over every question is at most 5% larger.

The smallest passing N ships. If none passes, all three are recorded here as
rejected with their numbers, GapFill stays OFF, and question 40 stays a ranker
question.

#### Result, 2026-11-20 (measured after the entry above was committed as 8cb995c)

`TestExternalLeverSweep` with `MOCHIII_SWEEP_ARMS=GAP`, on a `git archive` copy
of 8cb995c, this laptop, one build per corpus, 197 questions, 25 minutes:

| arm | in49 | in28 | ext40 | ext20 | fresh60 | context | verdict |
|---|---|---|---|---|---|---|---|
| SHIPPED | 35 | 24 | 33 | 14 | 53 | 5,472,498 chars | — |
| GAP30 | 35 | 24 | 33 | 14 | 53 | +0.4% | fails |
| GAP60 | 35 | 24 | 34 | 15 | 53 | +0.8% | fails |
| GAP90 | 35 | 24 | 34 | 15 | 53 | +1.3% | fails |

**Rejected: GapFill stays OFF.** No arm gained a tuning question, so none met
"in49 +2", and question 40 was not won back at any gap size. It was not
diagnosed further, inside the plan's one-day box. The likeliest reason, not
verified: gap steps come after every widening, and the budget is spent by then.

GAP60 and GAP90 did deliver two more outside questions (flask #2 held-out,
gson #2) and lost nothing anywhere, for 0.8% more context. That is recorded,
not banked: the rule was written before the measurement, and shipping on a
gain it did not ask for is the thing pre-registration exists to prevent. A
later round may pre-register GapFill against FRESH outside questions.

Question 37's correction is in the SHIPPED row (35 on this laptop). The old
number is printed beside it on every run, and no floor moves for it.

### 2026-12-12 — edit-shaped retrieval rebuilt on today's code (roadmap B2): DELIVERED 4/12, H6 is real

`TestMutationEditRetrievalEval` (`daemon/mutation_eval_test.go`) replaces the historical-tree edit eval for this question. It indexes a checkout of HEAD (14,501 chunks), puts one realistic one-line bug in, re-indexes that file as the daemon does, and asks with the raw `go test` output. The 12 cases and the reading rule were committed before the first run (54ae0f0). This is that run, at 54ae0f0: k=10, candidate pool 60.

| case | delivered | file delivered | prod rank | full rank | semantic rank |
|---|---|---|---|---|---|
| utf8-cut-splits-rune | no | no | – | 2146 | 3103 |
| vision-refusal-400-missed | no | no | – | 149 | 146 |
| capfield-keeps-newline | no | no | – | 3287 | 2318 |
| bidi-pdi-passes | yes | yes | 10 | 10 | 250 |
| frac-upside-down | no | yes | – | 39 | 2976 |
| merge-misses-touching-spans | no | no | – | 56 | 60 |
| instructions-name-case-sensitive | no | no | – | 981 | 941 |
| refused-key-no-fallback | no | yes | – | 175 | 138 |
| zdr-backup-rule-inverted | yes | yes | 3 | 3 | 1623 |
| peer-uid-check-only-root | yes | yes | 2 | 2 | 7 |
| credential-flag-case | yes | yes | 5 | 5 | 120 |
| nvidia-key-unscrubbed | no | no | – | 632 | 229 |

**The rule decided: 8 or fewer, so the misses are classified.**
- Seven of the eight misses are **outside the candidate pool**: semantic ranks 138 to 3,103. Only `merge-misses-touching-spans` was fetched (semantic rank 60), and it was reranked out (full rank 56).
- So H6 is real on today's code. The raw failure text is not similar to the code that has to change.
- Three of the four hits came through the lexical tier, not similarity: semantic ranks 120, 250 and 1623 against production ranks 5, 10 and 3.

**Why, read from the cases rather than guessed.** Only 1 of the 8 failing tests calls the broken function directly (`refusesImages`). In the other seven the bug is one or two calls below what the test calls, mostly in the same file: `clipUTF8` under `renderToolResult`, `capField` under `flattenContent`, `spliceChunk` under `mergeAdjacentChunks`, `texFrac` under the markdown renderer, `valueNamesInstructions` under the auto-approve rule, `fallbackWorthy` under the fallback router, and the `scrubPatterns` table under the scrubber. The failure names the test and what it expected. Nothing in it resembles the helper.

**What this does not say.** In agent mode the model can open the test and follow its calls with its own tools, so this measures the first context it is given, not whether it finds the bug. The next lever is structural, not similarity: from the failing test's resolved lines, follow its calls to their definitions and their same-file callees. That is a separate change, to be pre-registered against this eval with the locate eval's DELIVERED floor as the guard.

### 2026-12-12 — pre-registered: follow the failing test's calls (H7)

**The change.** When the question holds a `file:line` that resolves into a `_test.go` file (what `go test` prints for a failing assertion), Mochiii reads the function around that line, follows the calls it makes to their declarations, and puts those declarations in the context as direct spans, after the spans the references themselves resolve to and before any similarity hit. It runs in `gatherContext` (questions without tools). Agent turns are unchanged: they search with their own tools. Every parameter is fixed here, before the code exists:

- **Hop 1:** the calls in the function that encloses the referenced line. A call `f(...)` or `x.f(...)` counts when `f` is declared in the same directory (the same package). A plain function is matched by name. A method is matched by name only when the package's non-test files declare exactly one method with that name.
- **Test helpers are looked through once.** A call that lands on a function declared in a `_test.go` file is not delivered, but its own calls are followed as hop 1.
- **Hop 2:** the calls in each hop-1 declaration that land on a declaration in the same file as that hop-1 declaration.
- **What is delivered:** whole declarations from non-test files only, hop 1 in the order the calls first appear and then hop 2, without duplicates. At most 8 declarations and at most 12,000 characters (of the 32,000 budget). A declaration that does not fit is skipped and the next one is tried.
- **Confinement:** the same rules as `fileref.go`: inside the workspace, not gitignored, no symlinks, and a bound on file size.

**The cases.** The 12 B2 cases, plus a **holdout of 8**. I designed the change from the B2 cases, so they cannot show that it works on bugs nobody studied. The holdout is chosen by `scripts/mutation-holdout.py` before the change is built:
- Files come from five packages in a seeded random order (seed 20261212).
- In each file, an operator in one of the first three plain comparisons is flipped.
- A case is kept only if a test of its package fails under `-failfast`. The case's filter is that test's exact name.
- At most one case per file. The packages are capped at 3 (daemon), 1 (daemon/mcp), 2 (clients/tui), 1 (protocol) and 1 (editapply).
- The B2 files and the files this change edits are excluded.

The selected cases are committed before the change, in the same file as the B2 cases.

**Measured in one run, two arms.** The same index, the same queries and the same similarity hits. The only difference is whether the new spans are added. The delivered context's size is recorded for both arms.

**Ship only if all of these hold:**
1. On the B2 cases, the new arm delivers the changed line in at least 3 more cases than the old arm.
2. On the holdout, the new arm delivers it in at least 2 more cases.
3. No case delivered by the old arm is lost by the new arm, in either set.
4. No question of the locate eval (`TestRerankEvalRetrievalRanking`) starts the new step: it is counted, and must be 0. The locate eval's DELIVERED count is unchanged on this branch.

If 1 passes and 2 fails, the change is not shipped. It is recorded here as fitted to the cases it was designed from. If 1 fails, it is not shipped either.

**Clarification, written while building and before any run.** Delivery already caps direct spans at 3 (`maxDirectSpans`, `fileref.go`), and that cap counted every span after merging. Left alone, it would cut the followed declarations to whatever the reference spans leave, usually one or two, so the bounds above (8 declarations, 12,000 characters) could never be reached. As built, the cap of 3 counts reference spans only. A span merged from a reference and a followed declaration counts as a reference. The followed declarations keep the bounds above. The existing rule that all direct spans together leave one of the k slots to similarity still holds, and so do the delivery's k spans and its character budget. Bar 3 is what shows whether the followed spans push out a similarity hit that used to deliver.

### 2026-12-12 — result: following the failing test's calls (H7) is not shipped

There was one run at 30d7d01, the change as pre-registered above, with both arms measured on one index (14,528 chunks, k=10, pool 60).

| | before | with the step | gained | lost |
|---|---|---|---|---|
| B2 (12 cases) | 4 | 7 | utf8-cut-splits-rune, capfield-keeps-newline, merge-misses-touching-spans | none |
| holdout (8 cases) | 5 | 6 | chatscope-92 | none |

- **Bar 1 (B2 gains at least 3):** passes, at exactly +3.
- **Bar 2 (holdout gains at least 2):** **fails**, at +1.
- **Bar 3 (nothing lost):** passes in both sets.
- **Bar 4:** 0 of the 49 locate questions start the step (`TestNoLocateQuestionFollowsAFailingTest`). The locate eval's DELIVERED count was not measured, because bar 2 had already decided.

By the rule written before the run, the change is not shipped. It is recorded as fitted to the cases it was designed from. The code, with its tests, is at 3dc48e6, and the next commit reverts it. 21 of 23 neuters were caught. The other two have no behaviour a test could catch: a symlink check that `shouldSkipFile` repeats, and a seen-set whose duplicates are already dropped. The holdout cases stay in `mutation_eval_test.go` for the next change.

What else the run shows. None of these changes the verdict, and none is acted on without a new pre-registration:
- **The holdout started higher.** Before the change it delivered 5 of 8, against 4 of 12 on B2: the failure text of these mechanically chosen bugs more often named the broken line itself. Only 3 holdout cases could gain, and 1 did. On B2, 3 of 8 misses gained. A per-miss rate is not what was pre-registered, and the bar is not reread after the fact.
- **Why the two holdout misses stayed misses.**
  - turnwriter-48: the failing test drives a daemon process, so the broken line is reached across a process boundary, not through calls. 6 declarations were followed, none of them the right one.
  - pathhazard-94: the failure names `confinement_conformance_test.go`, a file name that exists in more than one directory, so no reference resolved and nothing was followed.
- **The cost.** Followed declarations take direct-span slots that similarity hits used to fill. The delivered context shrank by more than 4,000 characters in 6 of the 20 cases. The worst was refused-key-no-fallback: 8 declarations followed, and 31,070 characters became 10,341.
