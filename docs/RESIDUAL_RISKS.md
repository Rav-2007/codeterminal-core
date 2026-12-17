# Residual risk register — clients/tui

<!-- coderefs: enforced -->

Opened 2026-09-04 during the production-hardening pass on the TUI.

**Its scope widened on 2026-09-05, again on 2026-09-08, and the title has not.**
R1.15 is release machinery, R1.16/R1.17 are `daemon/`, `editapply/` and
`scripts/`, and R1.18-R1.28 are `daemon/`, `helper/`, build tooling and one dependency. The heading still says
"clients/tui", which is now narrower than the contents by two passes.
Recorded rather than silently retitled: a reader who came here for TUI risks
needs to know the file grew, and renaming it would break every inbound
reference. The next pass that touches the heading should widen it.

Every entry here is something **known, measured, and deliberately not fixed**.
That is the point of the file: a risk that was reasoned about and accepted is a
different object from one nobody noticed, and only the first kind can be
re-decided later. An empty register does not mean a clean system; it means the
register is not being used.

Each row carries the same five fields, and a row missing one of them is not
finished:

| Field | Why it is mandatory |
|---|---|
| **What it is** | Stated as the failure, not as the code |
| **Why deferred** | The reasoning, so it can be disagreed with |
| **Blast radius** | What actually happens — separates waste from compromise |
| **Pinned by** | The test that fails if the situation changes |
| **Trigger** | The specific fact that makes this urgent. Written in advance, because the moment it arrives is the moment nobody has time to re-derive it |

---

## Decisions recorded — 2026-09-13, by Ravi Kiran, `daemon/` owner

All five items of [`DECISION_MEMO_2026-09-04.md`](DECISION_MEMO_2026-09-04.md)
have a written verdict. The release gate they blocked is closed.

| Item | Verdict | Trigger |
|---|---|---|
| 1 — outbound scrub bypassed by one turn (R1.22 / F-1) | **FIXED** (1a + 1b) | n/a |
| 1 — migration of pre-fix rows | **PURGE** (schema v4) | n/a |
| 1c — scrub assistant turns | **DECLINED** | **TRIGGER: NONE STATED** |
| 2 — `/mcp-server` stderr (R1.5) | **FIXED** at `mcp.Connect` | n/a |
| 3 — inbound model text (R1.6) | **ACCEPTED IN WRITING** | transcript export, multi-user transcript access, or telemetry sampling conversation content |
| 4 — four fuzz targets generate nothing | **FIXED** (lazy build) | n/a |
| 4 — fuzz gate fatal? | **STAYS LOUD-BUT-NON-FATAL** | **TRIGGER: NONE STATED** |
| 5 — panic containment (R1.23) | **FIXED, ours only**; the SDK's four stay OPEN | the next `go-sdk` upgrade, or the first unexplained daemon exit with an MCP server configured |
| `backup_log.txt` personal email | **DELETE FROM HEAD**, history left | **TRIGGER: NONE STATED** |

Where no trigger was stated, this register says **TRIGGER: NONE STATED** rather
than inventing a plausible one. An accepted or deferred row without a concrete
reopening condition is a postponement, and saying so is the only honest way to
record it.

### The root cause, recorded because it is the finding

**The `daemon/` owner was an UNASSIGNED ROLE, not an unresponsive PERSON.** Those
are different failures and must never share a phrase (M5). Nobody declined to
read the memo. Nobody was asked, because nobody had been named.

The cost, stated in findings rather than in weeks: **the same defect was derived
three times independently** — as item 1 on 2026-09-04 (by execution), as R1.22 on
2026-09-08, and as F-1 on 2026-09-12 — by three passes that each measured it from
scratch because nothing pointed at the document that already had it.

The memo predicted this, and was right twice. Its delivery status recorded the
first duplicate and named the cause: *"That is the cost of an undelivered
document stated in hours: the same finding, found twice."* It became three.

**Assigning the role is what fixed this, not any of the five patches.** A register
whose owner column reads "UNIDENTIFIED" produces re-derivation indefinitely, and
no amount of analysis inside the document substitutes for someone being
accountable for reading it.

## Reconciliation — 2026-09-04, end of the pass

**Read end to end against the tree, and every pinning test re-run today.** The
earlier reconciliation (after tasks 3.5–3.10) is superseded by this one; where a
row changed since, the note says how.

**Status is one of: OPEN (still true, still unfixed), CLOSED (the situation no
longer exists), or SUPERSEDED (replaced by a different row).**

| Row | Status | Evidence today |
|---|---|---|
| R1.1 pty destruction delivers no SIGHUP | **OPEN** | `TestKnownGapClientOutlivesADestroyedPTY` PASSES (2.05 s), so the gap is still open. **Linux-only** — see the note below. |
| R1.2 over-long CSI leaks parameter bytes | **OPEN** | `TestOverLongCSIBoundary` and `TestHeldBytesNeverExceedTheCeiling` both PASS. 14 shapes, boundary still exactly 65/66. |
| R1.3 one-shot stdout not byte-stable | **OPEN by decision** | `TestOneShotOutputIsFiltered` PASSES on every platform; `TestRealBinaryPipedIntoAnEarlyReaderExitsCleanly` PASSES on Linux only. |
| R1.4 review/approval buffers hold raw bytes | **OPEN by design** | All three guards PASS. Re-checked the row's load-bearing clause: **still no copy, export or clipboard sink in the client** — no `clipboard`, no OSC 52, no write path outside the terminal. `/mouse` does not create one; it hands selection back to the terminal, which copies already-filtered text. |
| R1.5 `/mcp-server` stderr unredacted | **CLOSED — FIXED. Decided by **Ravi Kiran, 2026-09-13**** | Chain re-traced end to end and both line references corrected (they had drifted). [Decision memo](DECISION_MEMO_2026-09-04.md) recommends **FIX**, in the daemon, ~40 lines. Still nothing pinning it. |
| R1.6 model-emitted secrets not redacted | **CLOSED — ACCEPTED IN WRITING. Decided by **Ravi Kiran, 2026-09-13**. TRIGGER: transcript export, multi-user transcript access, or telemetry sampling conversation content** | P5.1 answered: the daemon matches on **shapes**, so the asymmetry is permanent and the memo recommends **accepting** it. But the row's own "sent back as history" clause turned out to hide a defect: nothing scrubs it on the way back out. Verified by execution. |
| R1.7 `git status` echoes git's output | **OPEN** | Unchanged in substance. Its code reference had drifted by 14 lines and is corrected; it now names `runGitStatus` as well. Still nothing pinning it. |
| R1.8 `ModelError.detail` safe by field privacy | **OPEN (forward guard)** | `daemon/modelerror.go:204` re-read today and still builds `detail` exactly as the row describes. Still a property, still no AST guard. |
| R1.9 1 MB paste costs most of a frame | **CLOSED** | Stays closed, on a **corrected figure**: the 3.6 number was measured with the input blurred, so the paste was discarded. Re-taken where it lands: **389 µs, identical at 0 bytes and at the 2 MiB ceiling**, spread 1.1×. |
| R1.10 locale reaches the input line | **OPEN** | `TestKnownGapTheInputLineFollowsTheLocale` PASSES, so the gap is still open. **Linux-only.** |
| R1.11 the ceiling can be overshot within one turn | **OPEN** | Still true and still bounded to one exchange; the soak asserts `len(m.turns) <= 500+2` and passes at both lengths. |
| R1.12 repainting a deep transcript costs real CPU | **OPEN — re-measured, and the row changed shape** | Was an extrapolation from a seventh of the bound. Now **22.4 ms p50 / 29.9 ms p99 at the ceiling**, over the 8 ms repaint budget at 2.8× **and over D-1's 16 ms hard per-Update ceiling at 1.4×**. Bounded, and over budget. |
| R1.13 onnxruntime and npm are scanned by nothing | **OPEN** | Re-verified: `scripts/govulncheck.sh` names five Go modules and nothing else; no gate anywhere runs `npm audit` or scans onnxruntime. |
| R1.14 the terminal client is not a release artifact | **CLOSED 2026-09-04** | P4.1. Builds on all three release runners, in the macOS signing list, ships as a standalone download with checksums, and asserted *out* of the `.vsix` by the packaging gate. It was never a residual risk: it made this document's own "CI green once" condition unsatisfiable. |
| R1.15 the release signs nothing — macOS secrets absent | **DEFERRED BY DECISION 2026-09-05 (founder)** | Found by an early dispatch of `release.yml` — **run `33921667448` on the fork `Rav-i24/Mochiii`**, whose `binaries (darwin-arm64)` job printed the dry-run warning at 21:34:48Z and whose `package` job then failed. This row cited `33922431985` instead (same fork, ten minutes later, same warning) and called it "first-ever" until 2026-09-18; it stopped being named as the opener on 2026-09-20. In either run: the signing step is a no-op without the five `MACOS_*` secrets, so darwin binaries are **unsigned** and Gatekeeper kills them. **The run is green either way** — fail-open, one layer up from the gate scripts. **Ruling: the first release ships Linux and Windows only; `darwin-arm64` is deferred until the secrets exist.** The machinery now enforces it — `scripts/release-signing-guard.sh`, keyed on **distributable**, verified on run `33938839311` **(remote: `Rav-i24/Mochiii`, the fork — as is run `33922431985` above; all three 404 on the canonical repository, where `release.yml` has run exactly once)**. **COMPLETED 2026-09-17: `darwin-arm64` removed from the target set entirely — see R1.15's section.** |
| R1.16 a gate whose expected count comes from the list it validates | **OPEN — a CLASS, SEVEN instances** | Opened 2026-09-05, widened 2026-09-09 and 2026-09-12. The seventh is the sharpest: the ratchet's vanished-floor sweep was false in **every CI run this repository has ever had**, and a correct-sounding comment was what concealed it. |
| R1.17 an ambiguous request body is refused with the wrong message | **OPEN — rough edge, deliberate** | Opened 2026-09-05 alongside the fix in `026fe48`. The refusal is correct; the message a client sees is `"prompt is empty"`, inherited from the duplicate-key precedent it was deliberately made to match. |
| R1.18 non-UTF-8 source files are embedded with U+FFFD, silently | **OPEN — NOT IMPLEMENTED, quality not security** | Opened 2026-09-05. `encoding/json` substitutes U+FFFD for every invalid byte in both directions, so a Windows-1252 file is vectorised with replacement characters where its punctuation was. Nothing reports it. |
| R1.19 two tripwires guard an incidental protection | **OPEN by design — one of them going RED is GOOD NEWS** | Opened 2026-09-05. The helper's liveness depended on an undocumented property of `encoding/json`; two tests now pin both ends of that dependency, and one of them fails when the risk disappears. |
| R1.20 a model-supplied tool name reaches a client-facing string unbounded | **OPEN — pre-existing, flagged in code before this pass** | Opened 2026-09-08. `daemon/agentloop.go:674` already names it: the same name that is bounded for `ToolActivity.Tool` travels into `Detail` on the refusal path unbounded. The audit-log instance of the same class was fixed this pass; this one was not. |
| R1.21 warn-mode's "secret-free" record confirms a guessed value | **OPEN — a claim narrower than it reads, not a leak** | Opened 2026-09-08. `daemon/chunkscrub.go:236` truncates SHA-256 to 32 bits; with the `value_len` in the note it accepts the true value and rejected 39 same-shape candidates in test. One-way is true; unverifiable is not. |
| R1.22 the scrub protects turn N; turn N+1 sends the same bytes raw | **CLOSED — FIXED. Decided by **Ravi Kiran, 2026-09-13**. Migration: PURGE** | **Opened 2026-09-04**, as item 1 of `docs/DECISION_MEMO_2026-09-04.md`; re-derived independently 2026-09-08 and only then noticed to be a duplicate. `daemon/server.go:707` persists the RAW prompt; `daemon/history.go:136` puts it back on the wire unscrubbed. The memo argues this is **not** a design question and RECOMMENDS FIX. |
| R1.23 five goroutine layers parse untrusted process output with no `recover` | **PARTIALLY CLOSED — ours FIXED, the SDK's four remain OPEN as a dependency-policy row. Decided by **Ravi Kiran, 2026-09-13**. TRIGGER for the SDK half: the next go-sdk upgrade, or the first unexplained daemon exit with an MCP server configured** | Opened 2026-09-09. `daemon/mcpruntime.go:206` plus four inside `modelcontextprotocol/go-sdk@v1.7.0`, which contains **zero** `recover()` calls anywhere. A panic in any kills the daemon and drops every client. |
| R1.24 the LSP header read is unbounded | **OPEN — the one validation gap on either boundary** | Opened 2026-09-09. `daemon/lsp_bridge.go:491` `ReadString('\n')` bounds neither a single header line nor their number, while the BODY is bounded at 8 MiB. Same shape as the `prefixWriter` flood that was already fixed. |
| R1.25 LSP teardown kills the process, not the group | **OPEN — asymmetry with MCP, consequence UNMEASURED** | Opened 2026-09-09. `daemon/lsp_bridge.go:530` calls `Process.Kill()` with no grace period; `daemon/mcp/stdioclient.go` kills the whole group unconditionally and is tested for orphans. gopls spawns `go` subprocesses. |
| R1.26 helper is outside every cross-platform check, and cannot join one | **FIXED 2026-10-19 — the structural cause is gone** | Opened 2026-09-09: `helper` linked `onnxruntime_go`, which is CGO-only, so `GOOS=windows go vet` reported "build constraints exclude all Go files". `helper/internal/ort` now calls ONNX Runtime's C API without cgo; helper is in `CROSSVET_MODULES` and in both arms of `make standalone`, and builds and vets with `CGO_ENABLED=0` for linux, darwin and windows on amd64 and arm64. |
| R1.27 the sandbox's confinement tests run only where CI relaxed the host | **OPEN — a real reason, stated rather than removed** | Opened 2026-09-12. `build.yml` sets `kernel.apparmor_restrict_unprivileged_userns=0` on its throwaway VM. The REFUSAL path no longer depends on that; the tests that check bwrap actually isolates anything still do, and cannot be stubbed. |
| R1.28 daemon's timing assertions were inline literals with no guard | **NARROWED 2026-09-12 — not closed** | Task 6 landed: `daemon/timingliterals_test.go` scans the whole workspace and all **17** comparison sites are now derived bounds. What remains is the larger half — the guard checks that a bound *names* something, not that the derivation is right, and it does not make any existing assertion stable. Four residuals stated in the row. |
| R1.29 an opaque secret the model writes into a third-party tool's arguments | **OPEN — narrowed 2026-11-20, the rest stated** | Opened and narrowed 2026-11-20. A secret Mochiii holds is now refused in any common encoding (`daemon/lanebcred.go`), a known shape is redacted, and a named one (`password`, `DB_PASSWORD=`) is redacted (`daemon/mcpargscrub.go`). An unnamed, shapeless value the daemon does not hold still reaches the approval prompt as text. |

### Three of these rows are pinned only on Linux

`TestKnownGapClientOutlivesADestroyedPTY` (R1.1),
`TestKnownGapTheInputLineFollowsTheLocale` (R1.10) and
`TestRealBinaryPipedIntoAnEarlyReaderExitsCleanly` (R1.3) live in
`//go:build linux` files, because allocating a pty is per-kernel. **On macOS and
Windows those three rows have no guard at all** — if any of the three gaps
closed on one of those platforms, or opened wider, nothing here would notice.

That is now said out loud rather than left implicit: `TestPlatformCoverageIsStated`
runs everywhere and prints, in the failing platform's own test output, which
suites did not run there. See *Per-platform status* in
[the readiness statement](TUI_PRODUCTION_READINESS_2026-09-04.md).

**Adding macOS to every push did not change this**, and the distinction matters
if someone reads the CI matrix and concludes otherwise. Since 2026-09-04 a
`macos (clients/tui, every push)` job builds, vets and runs the suite on darwin
for every branch push — proved on run `33901690615`, on the fork
`Rav-i24/Mochiii` (it 404s on canonical) — but the five pty-backed
files are `//go:build linux` and do not compile there at any trigger. **These
three rows are pinned on Linux and nowhere else, before and after.** Closing that
means a darwin pty helper, which is engineering rather than scheduling and is not
done. `exitsignals_unix.go`'s header now says so at the point of edit.

### What this re-read found in the register itself

**Two of its four code references had drifted** — R1.7's by 14 lines, R1.5's by
15 — pointing at unrelated code in files still long enough that nothing noticed.
Both are fixed, both now name their function as well as their line, and
`scripts/docs-coderefs.sh` fails the build if a reference in this document points
at a line that does not exist. That gate found two more ambiguous references in
the decision memo on its first run.

---

### R1.5 and R1.6 — RESOLVED 2026-09-13

> **This section is superseded and kept for the record.** R1.5 is FIXED and R1.6
> is ACCEPTED IN WRITING with a trigger, both decided by Ravi Kiran on
> 2026-09-13. What follows described the five weeks in which the memo existed
> and had no reader; it is left standing because the reason it was true is the
> finding, and deleting it would erase the evidence for the root cause recorded
> above.

### (superseded) R1.5 and R1.6 are unfixed BY DECISION, and PENDING DELIVERY

**Corrected 2026-09-05, and the correction is the whole point of these two rows.**
They previously read "PENDING THE DAEMON OWNER", which asserts that an owner was
told and has not answered. **That was never true.**
[docs/DECISION_MEMO_2026-09-04.md](DECISION_MEMO_2026-09-04.md) was **committed**
on 2026-09-04 and **handed to nobody**. No recipient has been identified, nobody
has been asked, and no one outside this branch knows the file exists.

**"Committed" and "handed to" are different states and must never share a
phrase.** A document nobody was told about is indistinguishable from one that
does not exist, so the honest status is not *awaiting a reply* but **awaiting
delivery** — and the two have different fixes. Awaiting a reply is solved by
someone finding ten minutes. Awaiting delivery is solved by somebody naming a
recipient, which nobody has been asked to do.

The memo is *written for* whoever owns `daemon/`, states a recommendation on
each item, and needs only a reply **once it reaches them**.
**A recorded deferral with a trigger closes the release gate exactly as well as a
fix does** — what does not close it is silence, and silence is currently
guaranteed, because the question has not been put to anyone.

### Why they were unfixed in the first place

Stated separately because the difference matters to whoever reads this next, and
a register cannot show it in a status column.

Both were **enumerated in full** during task 2.3a — every sink, whether it is
reachable, what could reach it, and its current state — and the enumeration was
reported. What did not happen is the fix, because **no go-ahead was given for
2.3c**, the structural redaction helper. That is the whole reason they are open.

So: someone who finds these rows later is not looking at something nobody
noticed. They are looking at a decision to defer, taken with the sinks known.
The constraint recorded for whoever does the work is that redaction must be
**structural** — a property of how the type is built — and not a pattern match
on the value, because a helper that greps for things that look like keys will
miss the one that does not. `ModelError` (R1.8) already has that shape and is
the model to copy.

Neither has a test pinning it. That is stated in each row and is not an
oversight: there is nothing yet to pin.

**A decision memo now exists for both:**
[docs/DECISION_MEMO_2026-09-04.md](DECISION_MEMO_2026-09-04.md).
It answers the question that gates them — `redactionsMsg` matches on **shapes**,
not on values the daemon provisioned, so R1.6 stays outbound-only and the
asymmetry is permanent — recommends **fixing R1.5** in the daemon by exact-match
stripping of provisioned env values, and records a **third finding neither row
contained**: the outbound scrub is bypassed by one turn. A secret the daemon
redacts from the prompt is persisted raw to `memory.db`, indexed in `turns_fts`,
and sent to the provider verbatim in the next turn's history. Verified by
execution. That one is a defect in an existing control rather than a request for
a new one.

---

## R1.1 — Destroying the pty delivers no SIGHUP; the client outlives its terminal

**What it is.** When the controlling terminal is destroyed outright rather than
sending a hangup, the client is never notified and keeps running. Diagnosed by
SIGABRT against the hung process: goroutine 1 parked in
`bubbletea.(*Program).eventLoop`, and the signal goroutine still sitting at its
first `select` having received nothing at all. No signal is delivered, so none
of the handling in `exitsignals_unix.go` ever runs — this predates that file and
is not caused by it.

**Why deferred.** The fix is either polling the tty for liveness or working
around Bubble Tea's event loop. Both are speculative changes to the render/input
path, and interleaving them with security work would mean shipping a terminal
behaviour change inside a commit series about escape filtering. Neither belongs
there.

**Blast radius.** Resource waste, not compromise. An orphaned process holding
about 8 MB, with no terminal to find it from. `pkill mochiii-tui` clears
it. It holds no lock, no lease, and no network subscription while orphaned, and
that is the only reason this is a low-severity row rather than a high one.

**Pinned by.** `TestKnownGapClientOutlivesADestroyedPTY`
(`clients/tui/exitsignals_pty_test.go`). It asserts the CURRENT behaviour, so it
**fails when the gap closes** and tells the reader to delete it and take the
win. Upstream would close this for free: a Bubble Tea release that registers
SIGHUP itself, or that exits when its input reader dies, resolves this with no
change here.

**Trigger that makes this urgent — write it down, do not re-derive it.** The
moment the client holds anything with a cost while orphaned:

- a lockfile, a flock, or any advisory lock (an orphan then blocks a live client);
- a lease, a reservation, or a quota hold against the proxy or daemon;
- an open subscription, a websocket, or a long-poll that bills or counts;
- a spawned MCP subprocess that outlives it, turning one orphan into a tree;
- anything metered by wall-clock rather than by request.

Any one of those converts this from wasted memory into a correctness or billing
defect, and it must be fixed before that change lands, not after.

---

## R1.2 — An over-long CSI leaks its parameter bytes as literal text

**What it is.** When an escape sequence exceeds the 64-byte ceiling, the parser
drops what it held and resumes reading at the offending byte. Those parameter
bytes — digits and semicolons — then render as ordinary visible text.

**Why deferred.** This is an accepted trade rather than a bug. The alternative
is to keep consuming until a terminator arrives, which lets a single
unterminated sequence swallow the entire rest of the conversation: a denial of
service that is strictly worse than some visible garbage. Buffering without
bound is not an option either, which is what the ceiling exists for.

**Blast radius.** Cosmetic. **No ESC survives by either route**, which is the
property that matters — the leaked bytes are inert text, and any new ESC
re-enters the parser.

**Pinned by.** `TestOverLongCSIBoundary` (`clients/tui/sanitize_test.go`), 14
shapes across the boundary, measured exactly: **65 bytes is the last that fits,
66 the first dropped**. Includes ESC at the resume point by both routes into it,
two over-long sequences back to back, and an over-long CSI followed by an OSC.
Each asserts chunk-invariance at every cut point and byte-at-a-time. All are
seeded into both fuzzers. `TestHeldBytesNeverExceedTheCeiling` pins the bound
itself.

**Trigger.** Two things reopen this: a terminal emulator that acts on partial
sequences before their terminator (the leaked bytes would stop being inert), or
a legitimate SGR sequence longer than 64 bytes appearing in real model output
(it would be dropped, and colour would be lost mid-answer). The second is worth
re-measuring if syntax highlighting is ever generated locally rather than by the
model.

---

## R1.3 — One-shot stdout is no longer byte-stable for control sequences

**What it is.** `mochiii-tui --prompt ...` filters its stdout
unconditionally. A caller piping that output no longer receives the exact bytes
the model sent. A comment in `oneshot.go` previously promised it would.

**Why deferred — this is a decision, not a deferral.** The promise was wrong
before it was broken. An escape written to a file is not defused, only deferred:
it executes the moment anyone `cat`s or `less`es that file, and one-shot output
landing in a log that someone greps later is exactly that path. Gating on
`isatty` would leave the sequence armed for whoever reads it tomorrow, so the
filtering is deliberately unconditional.

**Blast radius.** A pipeline that depended on control sequences passing through
breaks. Nothing that reads the answer as text is affected: **the text of the
answer is byte-stable** — every printable character, newline and tab, in order,
unchanged — and only control sequences are removed, colour excepted.

**Pinned by.** `TestOneShotOutputIsFiltered`
(`clients/tui/sanitize_wiring_test.go`) asserts stdout is clean and the answer
text survives. `TestRealBinaryPipedIntoAnEarlyReaderExitsCleanly` covers the
pipe path end to end.

**User-facing.** Recorded in `docs/RELEASE_NOTES.md`, which is where a user
will look; this row exists so the *reasoning* survives, not to replace that.

**Trigger.** A user reporting a broken pipeline. The answer is not to re-enable
pass-through but to give them a documented escape hatch, which does not exist
today and should be designed rather than added reactively.

---

## R1.4 — The edit-review and approval buffers hold raw bytes by design

**What it is.** Two structures are deliberately **not** sanitized at ingest:
`m.reviewPrepared` (a prepared edit) and `m.pendingApproval` (a tool-approval
request). Both are filtered only at render.

**Why deferred — again a decision.** Each has a reason it cannot be cleaned at
ingest. The edit block's bytes are **written to disk** if approved, and a file
may legitimately contain escape sequences (this repository has such a fixture),
so filtering on the way in would corrupt the edit it is about to apply. The
approval request's bytes are what the **daemon binds its approval digest to**,
so altering the stored copy breaks the binding rather than protecting it.

**Blast radius.** If a future render path forgets to filter, model-authored
bytes reach the terminal on the approval screen — the screen where a user
decides whether a tool may run. That is forged consent, not a display bug. It is
the highest-consequence display path in the client.

**Pinned by.** `TestRawByteStructuresHaveNoNewReaders`
(`clients/tui/sanitize_guard_test.go`) reads the package's own AST and fails on
any new function touching either field, with a per-entry note saying which of
them sanitizes and which does not render at all.
`TestApprovalPanelCannotBeRepainted` and
`TestReviewPanelIsFilteredButTheEditIsNot` assert both halves: filtered on
screen, byte-exact in store.

**Constraint that must survive the guard being edited — this is why the row
exists.** The AST guard is a list a human maintains, so it can be widened by
adding a name to it. The rule the list is enforcing is:

> Any new path that puts either buffer in front of a person, or into any sink
> other than the file writer and the approval digest, must sanitize it first.
> **There is no copy, export, or clipboard sink in this client today** —
> `atotto/clipboard` is an indirect dependency of Bubble Tea that this package
> never calls, and no slash command writes a transcript. That fact is load
> bearing: it is *why* guarding the render paths is sufficient. **A new sink
> invalidates that reasoning and needs its own filtering.**

**Trigger.** Adding any of: a copy-to-clipboard binding, a transcript export or
save command, a crash-report uploader, structured logging of model state, or a
second client rendering the same buffers.

---

## R1.5 — The `/mcp-server` path puts daemon and MCP-server stderr on screen unredacted

*(From the 2.3a enumeration. No fix was authorised; recorded rather than dropped.)*

**What it is.** `runMCPServerList` (`clients/tui/slash.go`, line 381 when this
row was written) runs `mochiii-daemon mcp list` with `CombinedOutput()` (line
411 then) and displays the result. *(Both were removed 2026-10-11, when the TUI began asking the running daemon instead of starting a second one — `clients/tui/mcpserver.go`.
The terminal client now shows the daemon's own report and no process's
stderr at all; a server's stderr goes to the daemon log through the redactor
in `mcp.Connect`. The VS Code client ran `mcp list` until 2026-10-13, when
`/mcp-server` began opening the MCP marketplace and its shell-out,
`mcpServerList.ts`, was deleted; its **Show MCP Tools** command asks the
running daemon, as the terminal does. No client runs the chain below any
more.)*
That captures the
daemon's **stderr**, and `mcp list` starts the configured MCP servers —
`daemon/mcpruntime.go:111` wires each server's own stderr into the same stream.
A third-party MCP server that prints its API key at startup surfaces it on the
user's screen. This is the only path in the client that puts daemon stderr in
front of a user.

**Why deferred.** No go-ahead was given for 2.3c, and the fix is a judgement
call rather than a mechanism: redacting a third party's stderr means either
pattern-matching on values — which the brief explicitly rules out, because a
grep for key-shaped strings misses the key that is not key-shaped — or dropping
stderr entirely, which removes the diagnostics that make `/mcp-server` useful
when a server fails to start.

**Blast radius.** A secret belonging to an MCP server the user configured is
displayed to that same user. It does not leave the machine and it is the user's
own credential, so this is disclosure-to-owner, not exfiltration. It becomes
serious when the output is pasted into a ticket or a screen recording — which is
exactly when someone runs `/mcp-server`.

**Pinned by.** Nothing yet. **This row is a gap in coverage, not just in
behaviour**, and that is stated plainly rather than implied.

**Decision memo, 2026-09-04.** The full chain is traced end to end in
[the memo](DECISION_MEMO_2026-09-04.md), which recommends FIXING this
one: `mcp.Connect` already computes `ServerEnv(cfg.EnvAllow)` and therefore holds
the literal bytes it handed the subprocess, so exact-match stripping is available
there and nowhere else. ~40 lines. The memo also records what such a fix cannot
catch — a credential the server reads from its own config, and the 23 variables a
launcher like npx adds on top — because a partiality you can enumerate is a
different object from a shape matcher's.

**Trigger.** Any of: shipping a default MCP server configuration that carries a
credential; a support flow that asks users to paste `/mcp-server` output;
or the daemon's own `ModelError.Detail()` becoming reachable from a subcommand
the TUI shells out to.

---

## R1.6 — Model-emitted secrets in the transcript are not redacted

*(From the 2.3a enumeration.)*

**What it is.** The scrubbing is asymmetric. The daemon scrubs **outbound**
prompts and reports what it removed (`redactionsMsg`, shown in the header).
Nothing scrubs **inbound** model text. If the model reads a `.env` through a
tool and quotes it back, that value lands in `m.turns`, on screen, and is sent
back to the daemon as history on the next turn.

**Why deferred.** Same reason as R1.5, and more sharply: redaction here can only
be pattern-matching, because the bytes arrive as ordinary prose with no
structure marking them as secret. The structural approach that works for
`ModelError` — an unexported field with a single named accessor — has nothing to
attach to when the secret is a substring of a sentence.

**Blast radius.** The user is shown their own secret, and it is re-sent to the
model as conversation history. Bounded by the fact that the model had to read it
first, which required a tool call the user approved.

**Pinned by.** Nothing. Recorded as an accepted gap.

**Trigger.** Transcript persistence to disk becoming readable by another user or
process; transcript export; or telemetry that samples conversation content.

**Decision memo, 2026-09-04 — and this row understated its own blast radius.**
[The memo](DECISION_MEMO_2026-09-04.md) recommends REJECTING an inbound
redactor and accepting this row in writing: `redactionsMsg` matches on shapes, so
"apply the same set inbound" means running ten regexes over prose — which the
brief rules out, which decision D5 already refused on measured data (33% of
chunks, zero precision), and which would stop a coding assistant from being able
to show you what an API key looks like.

The row says a model-emitted secret "is sent back to the daemon as history on the
next turn". What it does not say, and what was verified by execution on
2026-09-04, is that **nothing scrubs it on the way back out**: `prepareHistory`
caps and annotates but does not scrub, and `persistTurn` writes the RAW prompt —
not `cleanPrompt` — to `memory.db` and its `turns_fts` index. So a secret the
daemon redacted on turn 1 goes to the provider verbatim on turn 2. That is a hole
in the control that exists, not the absence of one that does not, and the memo
treats it separately and recommends fixing it.

---

## R1.7 — `git status` failures echo git's own output

*(From the 2.3a enumeration. Lowest severity row here.)*

**What it is.** `runGitStatus` (`clients/tui/slash.go:305`) runs `git status
-sb` and, on failure, prints `git status failed: %v` plus the combined output at
`clients/tui/slash.go:319`. A git error
can name a remote URL, and a URL with embedded credentials
(`https://user:token@host`) would be echoed verbatim.

**Why deferred.** `status -sb` is local-only and does not print remotes, so
reaching this requires a git error that names one. Non-zero likelihood, very
low.

**Blast radius.** A credential embedded in a git remote is displayed to its
owner. Same disclosure-to-owner shape as R1.5.

**Pinned by.** Nothing.

**Trigger.** Adding any slash command that runs a network-touching git
subcommand (`fetch`, `pull`, `push`, `remote -v`, `ls-remote`), where naming the
remote URL in an error is normal rather than exceptional.

---

## R1.8 — `ModelError.detail` is safe by field privacy, not by redaction

*(Forward guard, not a finding — recorded because the thing it guards is the
highest-value leak in the system.)*

**What it is.** `daemon/modelerror.go:204` builds `detail` as `"model API
returned %s: %s"` with the raw upstream response body. A provider's 401 body
commonly echoes a partial API key. That string is **client-unreachable today**:
`detail` is unexported, `Error()` returns a fixed per-class message from the
`clientMessages` map with no interpolation, and `Detail()`'s only six callers
are all `logger.Printf` into daemon stderr.

**Why it is here.** The safety is one line of code deep. A single
`Error: modelErr.Detail()` on any wire path sends a provider's response body —
and whatever key fragment it echoes — straight to `errors.New(tok.Error)` in the
TUI, into `m.turns`, and onto the screen.

**Blast radius if it regresses.** The highest of anything in this register: a
live credential fragment on screen and in conversation history sent back
upstream.

**Pinned by.** Nothing in this repository yet. `Detail()`'s doc comment says
"never put it on the wire", which is a convention, and this pass has already
measured that a convention fails inside the commit that establishes it.

**Trigger.** Any new `Error:` assignment in the daemon's client-facing response
types. An AST guard on `Detail()`'s callers — the same shape as
`TestRawByteStructuresHaveNoNewReaders` — is the obvious mechanism and is not
built.

---

## R1.9 — A 1 MB paste costs most of a frame, and 3.2 will not fix it — **CLOSED 2026-09-04**

*(Opened by the 3.1 benchmark harness, 2026-09-04.)*

**What it is.** `Update` handling a 1 MB paste runs at **40–100% of D-1's 16 ms
frame budget**, measured on the reference machine (13th Gen i5-1340P). It is the
most expensive single input the client accepts.

**Why it is a register row and not a filed violation.** It does not reproduce as
a breach. Four samplings of the same input, same machine, same code gave medians
of **6.3 ms, 13.6 ms, 14.5 ms and 16.6 ms** — a 2.6× run-to-run spread that
straddles the ceiling. Stating it as "over budget" would be as wrong as stating
it as "within budget"; what is true is that it has no reliable headroom.

**The part that matters for planning:** this was measured on an **empty
transcript**. The cost is in handling a million runes of input, not in the
transcript render. **Task 3.2's render cache will not close it.** Closing it
needs its own bound on pasted input — truncation with a visible notice, or
moving the work off the event loop.

**Blast radius.** One dropped frame on paste. Input latency, not correctness. On
a slower machine — a CI runner, an older laptop — it is over budget rather than
near it.

**Pinned by.** `TestNoUpdateExceedsOneFrame/1MB_paste`
(`clients/tui/renderbench_test.go`). D-1's 16 ms is **reported with the distance
printed on every run**; what is asserted is 3× the budget, because the
measurement cannot resolve finer than its own noise and two earlier versions of
this test flapped — once in each direction — trying. The deterministic gate on
this path is `TestPerTokenAllocationsAreBounded`.

**Trigger.** Any of: a report of paste lag; adding syntax highlighting or
validation on the input path, both of which multiply per-rune cost; or the 3×
assertion firing, which would mean the cost has grown past anything noise
explains.

**CLOSED 2026-09-04 by task 3.6.** Measured at 1 MB: **15.6 ms → 0.30 ms**
median, 2% of a frame, at 0 and at 240 prior turns. The row's own prediction
held — the render cache did not touch it, because the cost was linear in the
paste and independent of the transcript. The cost was not where it was assumed
to be either: the key handler called `msg.String()` twice before the input saw
anything, building a megabyte string each time, and bounding the paste after
that point measured no improvement at all.

It also closed a **second, more serious defect that was not in this row**: the
prompt box had silently dropped everything past 4,000 characters since it was
written. The header now says how many characters arrived, were kept and were
dropped. The gate is deterministic — no more runes reach the input than can be
kept — because neutering proved a timing assertion would not reliably catch its
own removal at a 15.6 ms median against a 16 ms ceiling.

**Corrected 2026-09-04 at P3.3, and the correction is not cosmetic.** The 3.6
measurement above was taken mid-stream, and `startTurn` **blurs the input** — so
`textinput` ignored the keys and that "0.30 ms" is the cost of a paste that was
bounded, reported to the user, and then dropped on the floor. The delta stands
(both halves were measured in the same state, and the cost removed —
stringifying a megabyte twice — was paid regardless of focus), but the absolute
figure was not the cost of a paste that lands.

Re-taken in the state where a paste is accepted, and at depth as well as empty:

| State | median | spread |
|---|---|---|
| Idle, transcript at the ceiling (accepted, 4,000 of 1,048,560 runes kept) | **389 µs** | 1.1× |
| Idle, empty transcript (the 3.6 comparison, re-taken) | **389 µs** | 1.1× |
| Streaming, at the ceiling (input blurred, paste dropped) | 28 µs | 1.6× |

**2% of a frame, and identical at 0 bytes and at 2 MiB** — the paste cost is
independent of transcript depth, which is what the row predicted and what the
bound guarantees: nothing about a paste touches the transcript render. The row
stays CLOSED, now on a number that describes the case a user is actually in, and
the spread is 1.1× rather than the 2.6× that made the original measurement
unusable as a gate. Pinned by `TestOneMegabytePasteIntoACeilingTranscript`, which
**fails if the paste does not land** — that assertion is what found the blurred
input.

That blur is a real product behaviour and is not a defect being recorded here:
keystrokes typed while an answer streams are discarded, deliberately. It is
worth knowing that a paste is among them.

---

## R1.10 — The input line still follows the locale; the transcript does not

**What it is.** `go-runewidth` decides the display width of **ambiguous** runes
(`→`, `±`, `·`, `※`, and the rest of Unicode's East Asian Ambiguous class) from
the locale, in a package-level variable set in `init()` from `RUNEWIDTH_EASTASIAN`
or, failing that, `LC_ALL` / `LC_CTYPE` / `LANG`. `bubbles`' `textinput` uses it
to decide how far to scroll an input line that overflows its width. So two
clients with identical state, identical width and identical terminal draw
**different bytes** if their locales disagree. Measured on the full `View()` with
an overflowing line of ambiguous runes: **892 bytes at `EastAsianWidth=0`, 865 at
`1`**.

**Why deferred.** It is genuinely ambiguous which answer is right — that is what
the Unicode class is called. Forcing the variable to a constant would make the
input line scroll *wrongly* for CJK users, who are the people the East Asian
width rules exist for, in exchange for determinism on a line that nothing caches
and nothing compares. That is a bad trade made on no evidence, and it would be a
behaviour regression in a locale this pass has no way to test properly.

**Blast radius.** Cosmetic, and confined to the input line: how far the text
scrolls when you type past the right edge. It does not reach the transcript.
`renderTranscript` resolves widths through `ansi.Wrap` and `lipgloss.Width`,
both of which use `x/ansi`'s `GraphemeWidth` method and **never call
`runewidth`** — verified by reading the call path and confirmed by measurement.
That matters more than the cosmetic part: the transcript is what task 3.2 caches
and what 3.4 compares byte-for-byte, and it is locale-independent.

**Pinned by.** `TestKnownGapTheInputLineFollowsTheLocale`
(`clients/tui/renderprofile_test.go`), which asserts **both** halves: that the
transcript renders identically under `RUNEWIDTH_EASTASIAN=0` and `=1`, and that
the full `View()` does not. The second assertion fails if the gap ever closes —
at which point this row and the note in `renderprofile.go` should be deleted and
the win taken.

**Trigger.** Any of: a CJK user reporting the input line scrolling wrongly;
anything starting to cache, diff or compare the **input** line the way 3.2
caches the transcript; or `bubbles` changing how `textinput` measures width,
which would show up as the pinning test failing in either direction.

---

## R1.11 — The transcript ceiling can be exceeded within a single turn

**What it is.** `enforceTranscriptBound` runs at the START of a turn, not inside
`appendTurn`. Between two turns the transcript can therefore exceed both
ceilings by whatever one exchange produces — one user turn, one assistant answer
and any tool-activity turns alongside them.

**Why deferred.** It is not a deferral so much as the price of correctness.
`streamAssistant` and every value in `activityTurns` are **indexes into
`m.turns`**, so evicting from the front shifts what they point at. Evicting from
inside `appendTurn` was the obvious placement and would have silently repointed
the streaming turn at somebody else's answer — a wrong-content bug, which is
strictly worse than a transient overshoot. The start of a turn is the one moment
no live index exists.

**Blast radius.** Bounded and small: the ceiling is a bound on SESSIONS, and a
single answer is bounded by the daemon and the model. A 2 MiB ceiling overshot
by one 50 KB answer is a 2.5% excursion that the next turn corrects.

**Pinned by.** `TestTwoThousandTurnSoakStaysWithinItsBounds`
(`clients/tui/transcriptbound_test.go`) allows exactly `defaultMaxTurns + 2` and
would fail if the overshoot grew beyond one exchange.

**Trigger.** Any change that makes a single turn able to produce unbounded
turns — streaming tool activity without a cap, or a sub-agent whose every step
becomes a turn. At that point the eviction has to move inside the turn and the
two index fields have to be rebased with it.

**The memory numbers this ceiling is anchored to, and a superseded figure.**
The ceiling derives from measurements taken on this tree: **8.6 MB idle,
13.7 MB at 120 turns** (consistent before and after the render cache — peak RSS
was not what the cache changed), and **30 MB at 2,000 unbounded turns** against
3.1 MB of heap in use once the bound is applied.

An earlier baseline figure was supplied for 120 turns and **could not be
reproduced across two attempts**, including varying the per-turn answer size
from 1.2 KB to 8 KB. It is deliberately not repeated in this register or in the
readiness statement, so that a reader who encounters it in older text — a
commit message, a superseded report — does not re-derive a ceiling from it.
**If a memory bound is ever recomputed, recompute it; do not inherit a number
from prose.**

---

## R1.12 — Repainting a transcript at the bound costs 22 ms, over budget

**Status: OPEN. Re-measured 2026-09-04 at the ceiling; the number below replaces
an extrapolation.** The row previously said the cost was unbounded and merely
rate-limited. That was written before task 3.5 put a ceiling on the transcript,
and linear-in-bytes with bytes bounded is bounded — so the risk had changed shape
and nobody had measured it. It is now bounded **and over budget**, which is a
different row from the one this was.

**What it is.** Coalescing (3.3) capped repaints at one per `refreshInterval`
(16 ms) but did not make a repaint cheaper. At the transcript ceiling —
**490 turns, 2,096,839 bytes, after 512 evictions**, both ceilings binding at
once — one repaint measures:

| | value |
|---|---|
| p50 | **22.4 ms** |
| p99 | **29.9 ms** |
| min / max | 21.9 ms / 42.3 ms |
| spread (max/min) | 1.9× |
| against the 8 ms repaint budget | p50 **2.8×**, p99 **3.7×** |
| against D-1's 16 ms hard per-Update ceiling | p50 **1.4×** |

**Both lines are exceeded, and the second one matters more.** 8 ms is the budget
for a repaint specifically — half a frame, leaving the other half for the input
that shares it. 16 ms is D-1's hard ceiling on *any single Update*, and a repaint
is an Update. **At the transcript bound the client breaches D-1's hard ceiling.**
That is stated here rather than softened: it was not true at the 240 prior turns
everything else in this pass was measured at, and it is true at the bound the
product actually permits.

**Where it goes**, medians at the ceiling, cache warm:

| Stage | Cost | Share | At 240 turns / ~300 KB, for comparison |
|---|---|---|---|
| `transcriptCache.render` | 334 µs | 1.5 % | 11 µs |
| `wrapToWidth` (`ansi.Wrap`) | **17.6 ms** | **79 %** | 2.69 ms |
| `viewport.SetContent` | 4.5 ms | 20 % | 0.61 ms |

The wrap and the viewport are both linear in total bytes to within 8 % over a 7×
range, so the shape was right — what needed measuring was which side of the
budget it lands on, and it lands on the wrong side. A **cold** repaint, cache
empty, as after a resize, is 31–47 ms.

**Why still deferred.** Neither remaining stage is ours. `ansi.Wrap` re-parses
the whole transcript; `bubbles`' viewport re-splits it and re-measures every
line, with `m.lines` unexported so there is no way to hand it an incremental
update. The two available fixes — caching the wrapped output per block, measured
byte-identical to whole-string wrapping at widths 1, 2, 20, 40, 80 and 200 so it
is available; or replacing the viewport — are both larger than this pass, and
this measurement was explicitly taken to inform that decision rather than to
start it.

**Blast radius.** CPU and battery during streaming in a session that has run to
the bound, plus **one frame of input latency at the bound**: a keystroke arriving
during a repaint waits up to 22 ms rather than the 3 ms it waits at 240 turns.
Not correctness, and not a stall — it is one repaint, not a queue, because
coalescing means the next repaint cannot start until 16 ms after this one
finishes. Nothing accumulates.

**Pinned by.** `TestRepaintCostAtTheTranscriptCeiling`
(`clients/tui/repaintceiling_test.go`) reports all of the above on every run with
the distance to the budget printed, and fails only on a 3× regression against
today's cost — the budget is knowingly unmet, and a permanently red gate is
indistinguishable from no gate within a week. The deterministic half is
`TestRepaintAllocationsAtTheCeilingAreBounded`: **39 allocations** per token plus
its repaint at the bound, against **2,734** with the render cache neutered.
`ceilingTranscript` fails the test if the transcript it built is not actually at
the ceiling, so the measurement cannot quietly run at half scale.

**Trigger.** A report of fan noise, battery drain, or laggy typing in a long
session. Two cheap moves exist and neither has been made: raising
`refreshInterval` from 16 ms to 33 ms halves the sustained CPU at a cost nobody
is likely to see in streaming text, and lowering the byte ceiling from 2 MiB
moves this figure proportionally. The expensive move — per-block wrap caching —
is the one that fixes it rather than trading against it.

---


**Re-measured 2026-11-20, with provenance (issue #13).** `coverage-ratchet.sh`
now runs `go test -v`, so every passing run prints this measurement instead of
discarding it (issue #17). On an Intel i5-1340P (16 threads), commit 3ac517c,
`scripts/coverage-ratchet.sh clients/tui` -- that is, under `-cover`:
**p50 23.5 ms, p99 45.9 ms** over 200 samples at the ceiling (min 22.1, max 51.5,
spread 2.3x). The p50 agrees with the 22.4 ms above within a millisecond; the
p99 is higher than the 29.9 ms recorded, under coverage instrumentation, so the
two p99s are not the same measurement. The row's verdict stands: bounded, and
over the 8 ms repaint budget and D-1's 16 ms ceiling. What to do about it is
#11, the owner's decision.
## R1.13 — Two dependency surfaces are scanned by nothing

**What it is.** `govulncheck` covers the five Go modules and nothing else. Two
things ship or run alongside them and are scanned by no gate in this repository:
the **onnxruntime native library** the embedder helper links against via CGO,
and the **VS Code extension's npm dependencies**.

**Why deferred.** Both need a different tool from the one in place, and picking
one is a decision about what the project intends to promise. Recorded here
rather than hidden inside `docs/ADR-002-vendoring-and-sbom.md`, which recommends
against an SBOM today partly *because* an SBOM covering only the Go modules
would omit precisely the component an auditor would care most about — and a
partial claim presented as complete is worse than no claim.

**Blast radius.** Unknown, which is the point: a reachable flaw in either is
invisible to every gate that currently reports green.

**Pinned by.** Nothing. This row is a coverage gap, stated as one.

**Trigger.** Shipping to anyone who performs a supply-chain review; a published
onnxruntime advisory; or adding any npm dependency to the extension that
handles untrusted input.

---

## R1.14 — The terminal client is not built by the release workflow — **CLOSED 2026-09-04**

**What it was.** `.github/workflows/release.yml` built `mochiii-daemon` and
`mochiii-embedder-helper`. It did not build `clients/tui`. The terminal
client was compiled and tested by CI but produced as a release artifact by
nothing.

**Why it was recorded as a risk and is now closed as a blocker instead.** The row
called this "a packaging decision rather than a defect" and declined to invent a
distribution channel. That reading was too generous, and the thing that exposed
it was one of this document's own release conditions: *"CI runs green once before
release."* That condition cannot be met for a target the release does not build.
A risk that makes a release condition unsatisfiable is not a residual risk; it
sits underneath the conditions.

**What was done.** `clients/tui` now builds on all three release runners —
`CGO_ENABLED=0`, verified pure Go, `-trimpath` like the other two — and ships as
a **standalone download** attached to the GitHub Release with a SHA256SUMS file,
not inside the `.vsix`. The extension neither references nor launches it, and
three copies of a 7.5 MB binary nothing runs would have added 22 MB of package
for nothing.

It is also in `scripts/macos-sign-and-notarize.sh`'s binary list. A standalone
binary a user downloads and runs from a terminal is precisely what gets
`com.apple.quarantine` attached; unsigned, Gatekeeper kills it with no
explanation — the same failure that made signing a hard gate for the daemon.

**Two gates, because one of them is editable by hand.** The staging loop asserts
**three targets in, three files out** and fails the release rather than
publishing a version with no terminal client in it. And `verify-vsix.js` now
lists `mochiii-tui` under MUST_NOT_MATCH, so the "it is not in the package"
half is asserted against the archive itself rather than trusted to a `cp` line —
the packaging self-test refuses it, and neutering the pattern turns the
self-test red.

**One real defect found while doing it.** The vsix staging used
`cp -a "artifacts/binaries-$TARGET/." daemon/`, a wildcard that would have
silently swept the new binary into every package. Replacing it with a named copy
introduced a second: `ls a b | head -1` under `set -euo pipefail` dies on the
missing `.exe` candidate — `ls` exits 2 and pipefail propagates it — so the job
would have failed *before reaching its own error message*. Both found by running
the loop rather than by reading it.

**Superseded fields.** *Blast radius* and *Trigger* no longer apply; the trigger
("any decision to distribute the terminal client as a binary") has fired and been
answered.

---

## R1.15 — macOS is deferred from the first release: nothing signs the darwin binaries

**Status: DEFERRED BY DECISION. Ruled 2026-09-05 by the founder** (the role this
repository's `docs/DECISION_PACK.md` uses for all eight prior rulings; no personal
name was supplied and none is invented here). **The first release ships
`linux-x64` and `win32-x64` only. `darwin-arm64` is deferred until the five
`MACOS_*` signing secrets exist.**

**Which state this row is in, stated once.** It is **deferred by decision** — it
is **not** "blocked on secrets". Those are different objects and this row must not
read as both, for the same reason R1.5 and R1.6 could not go on sharing a phrase
with R1.3. Nothing about the first release is now waiting on the secrets: the
platform set was decided and the release can proceed without them. What the
secrets govern is *when macOS rejoins*, which is the trigger, not the blocker.

*(Opened 2026-09-05 by `release.yml`'s **second** dispatch — `33922431985` on the
fork `Rav-i24/Mochiii` — and already visible in its **first**, `33921667448`, ten
minutes earlier. This parenthesis read "the first dispatch of `release.yml` in the
workflow's existence" until 2026-09-20: the 2026-09-18 correction removed that
superlative from the register row and named it in this section's closing
paragraph, and **did not sweep the rest of the section for it**. It could not have
been found by reading anything.)*

**What it is.** `.github/workflows/release.yml`'s **Sign & Notarize (macOS)**
step runs `scripts/macos-sign-and-notarize.sh`, which is written to be a **no-op
when the five `MACOS_*` secrets are absent**. They are absent. The step takes its
dry-run branch, the job goes green, and the release produces **unsigned
darwin-arm64 binaries**. Gatekeeper attaches `com.apple.quarantine` to a
downloaded unsigned Mach-O and kills it, so the daemon never starts and the user
sees an unexplained "daemon not running".

Measured, not inferred — run `33922431985` on the fork `Rav-i24/Mochiii`, job
`binaries (darwin-arm64)`. The identical four lines appear in `33921667448` ten
minutes earlier, at `2026-09-04T21:34:48Z`:

```
[macos-sign] WARNING: No MACOS_CERT_P12 or MACOS_CERT_P12_BASE64 secret supplied.
[macos-sign] Signing step completed in DRY-RUN mode (unsigned).
[macos-sign] WARNING: darwin-arm64 binaries will remain UNSIGNED.
##[warning] darwin-arm64 binaries are UNSIGNED. Gatekeeper will quarantine them
and the daemon will not start. Do not publish this target.
```

The step's own env block shows all five secrets resolving empty.

**Why unfixed.** The secrets are **repository-admin scope**, not this branch's
and not this pass's. Nothing in the tree can supply them, and inventing a
signing identity is not a change a code branch gets to make. The workflow half is
already correct: the script, the signing list and the warning all exist and all
behave as designed. What is missing is a credential somebody has to install.

**Blast radius.** A **published macOS artifact that does not run at all** — the
worst shape available, because it fails after download with no diagnostic the
user can act on. The workflow's own comment states the trade in as many words:
*"shipping an unsigned macOS package is worse than shipping none."* **Linux and
Windows are unaffected**; their binaries are unsigned by design and only
SmartScreen warns.

**Pinned by.** The workflow's **own warning**, which fires on every release run
until the secrets exist — both from the script and from the `Record signing
status` step, which emits a GitHub `::warning` naming the consequence.

**And the reason this went unnoticed until today is worth more than the row.**
**The run is green either way.** A step written to be a no-op reports *success*
for the state in which it did nothing, so every reading of `release.yml` — and
there were several during P4.1 — saw a signing step present, correct and wired
into the binary list, and concluded signing was handled. It is the **fail-open
pattern the gate audit removed twelve instances of**, appearing one layer up, in
the release pipeline rather than in a gate script: *inspected nothing, reported
ok*. The audit checked `scripts/`; nobody had pointed the same four questions at
a workflow step. **A warning is not a gate.** Making this fail closed — refusing
to produce a darwin artifact at all without the secrets — is the obvious
mechanism and is deliberately not built here, because it would turn every branch
dispatch of `release.yml` red and that is the release owner's call, not this
branch's.

**Trigger — unchanged by the deferral, and it now carries two meanings.** This
row closes when the five `MACOS_*` secrets are added and the warning stops firing
on a release run. No judgement is required and nothing has to be re-derived: the
workflow says which state it is in, on every run, in its own log. **And since
2026-09-05 the same condition also means "this reopens when someone wants macOS
shipped"** — the deferral and the technical gap close together, because the only
thing standing between the current state and a shippable darwin artifact is the
credential.

### The machinery now matches the ruling — the signing guard, 2026-09-05

**It did not, and that was the gap.** On a real tag `release.yml` would have
attached **two unsigned darwin assets** — the `darwin-arm64` `.vsix` and the
standalone `mochiii-tui-darwin-arm64` — because the `files:` list globs
`out-vsix/*.vsix` and `out-bin/mochiii-tui-*`, and both swept darwin in,
with **both checksum manifests naming them**. The release is a **draft**, so a
human still clicks publish, but a draft with the assets already built, named and
checksummed is not a control. **A decision the pipeline does not implement is a
decision in one place only.**

`scripts/release-signing-guard.sh` closes it, approved and built 2026-09-05.

**The predicate is "was this signed?", not "is this darwin?"**, and that is the
whole design. A hard exclusion was **rejected**: it would encode *"we do not ship
macOS"* in the machinery when the ruling is that macOS is **deferred**, leaving a
line somebody must find and revert the day the secrets land with nothing that
notices if they do not — a second place the ruling lives, and this repository has
been burned by that shape twice (the debt-marker "gate" that checked one module
of six; the register checker that missed a fourth register).

#### The marker asserts DISTRIBUTABLE, not CODESIGNED

**This distinction is the row's most reusable sentence and is written down so a
fifth path is judged against the right question.** `SIGNED-<target>` is written
**only when the binaries are both codesigned AND notarized**, because
**Gatekeeper blocks a signed but un-notarized download exactly as it blocks an
unsigned one** — the user's failure is identical, so the release predicate must
treat them identically. A marker meaning merely "codesign exited zero" would be
technically accurate and operationally wrong, and a reader seeing
`SIGNED-darwin-arm64` would reasonably conclude it ships.

**Four paths end without that marker.** Enumerated so a fifth added later is
visibly not covered:

| # | Path | `reason=` |
|---|---|---|
| 1 | no target binaries found in `DIST_DIR` | `no-binaries` |
| 2 | no signing certificate supplied | `no-certificate` |
| 3 | host is not macOS | `not-macos` |
| 4 | **signed, but notarization credentials incomplete** | `not-notarized` |

Path 4 was **not** in the approved specification, which said the predicate was
"signed". It was added because that branch previously fell through to
*"completed successfully"*, so a marker written there would have said *signed*
and reproduced this row's own blast radius one step further along. Flagged at
the time rather than done silently, and confirmed by the founder the same day:
**the marker's meaning is distributable.**

**Fail closed.** The guard keys on the **presence of `SIGNED-<target>`**, never
on the absence of `UNSIGNED-<target>`. Reject-by-default, the same rule as the
terminal sanitizer: a path added later that forgets to write anything is treated
as **unsigned**, which is the safe direction. `UNSIGNED-<target>` carries a
machine-readable `reason=` for diagnostics only and the guard never needs it to
reach the right answer. `SIGN_TARGET` is required and deliberately not defaulted
— the marker's name decides what may ship, so a guess is worst there.

**Two behaviours, split on the trigger**, and the split is what made this
buildable at all:

| Trigger | Marker absent |
|---|---|
| `workflow_dispatch` | **Exclude** that target's assets, warn loudly, job stays **green** — a dispatch is a rehearsal and must stay usable. A guard that turned every branch dispatch red is why this was left unbuilt before. |
| tag `refs/tags/v*` | **Fail the job** — a tag is a release, and silently shipping fewer platforms than the tag implies is its own fail-open. |

**Manifests are regenerated, not edited.** Both `SHA256SUMS` and `SHA256SUMS-tui`
named the darwin assets; a manifest listing a file the release does not carry
reads as a missing download rather than a deliberate omission, and hand-pruning
lines is how a checksum and its file drift apart. Rebuilding from what is on disk
cannot disagree with what is on disk.

**The build and staging jobs are untouched.** Darwin is still built, packaged and
staged, and both `upload-artifact` steps still carry it — rehearsing the build is
the point of a dispatch. The guard runs after them and controls only what is
**released**.

#### What this buys the person who adds the secrets

**`darwin-arm64` ships with ZERO EDITS the day the five `MACOS_*` secrets land.**
No line to revert, no flag to flip, no second place the decision lives: the
signing step produces the marker, the guard stops excluding, and the target is in
the release. That property is the reason this shape was chosen over a hard
exclusion, and it is recorded here because this row is where somebody adding
those secrets will look.

**And the same mechanism covers Windows Authenticode later without a second
guard.** `win32-x64` moves from `NO_SIGNING_NEEDED` to `NEEDS_SIGNING`, its
signing step writes `SIGNED-win32-x64`, and the release side already understands
it. Every built target must appear in exactly one of those two lists; an
unclassified target **fails** rather than defaulting to "no signing needed",
which is the same rule `scripts/coverage-floors.txt` applies to packages.

#### Neutered before it was trusted

40 assertions pass, and **six neuters were each demonstrated RED** rather than
reasoned about:

| Neuter | Assertions that went red |
|---|---|
| A — `is_signed` always returns true | 13 |
| **B — key on the ABSENCE of `UNSIGNED` instead of the PRESENCE of `SIGNED`** | **2** |
| C — drop the manifest regeneration | 1 |
| D — treat a tag like a dispatch | 9 |
| E — signing path 2 forgets to write its marker | 4 |
| F — signer defaults `SIGN_TARGET` instead of failing | 1 |

**B is the one to notice.** It is the fail-open inversion the entire design turns
on — the plausible, tidy-looking refactor a future reader might make, reasoning
that "no UNSIGNED marker means it must be fine". It is not fine: a signing path
that writes nothing at all then reads as signed. **That inversion was tested, not
assumed**, and it fails two assertions including the reject-by-default case. Do
not "simplify" it back.

#### Verified on a real runner — dispatch branch

**Run `33938839311` on the fork `Rav-i24/Mochiii`, commit `d48530d`,
`event: workflow_dispatch`: success**, all
four jobs, `publish` skipped by design. The guard's own log:

```
[signing-guard] ref=refs/heads/audit/adversarial-pass (tag release: no)
[signing-guard] WARNING: EXCLUDING darwin-arm64 from the release: unsigned (no-certificate).
[signing-guard] regenerated out-vsix/SHA256SUMS
[signing-guard] regenerated out-bin/SHA256SUMS-tui
[signing-guard] excluded from release: darwin-arm64
[signing-guard] --- release input, after the guard ---
[signing-guard]   WOULD ATTACH  mochiii-vscode-linux-x64-0.0.1.vsix
[signing-guard]   WOULD ATTACH  mochiii-vscode-win32-x64-0.0.1.vsix
[signing-guard]   WOULD ATTACH  SHA256SUMS
[signing-guard]   WOULD ATTACH  mochiii-tui-linux-x64
[signing-guard]   WOULD ATTACH  mochiii-tui-win32-x64.exe
[signing-guard]   WOULD ATTACH  SHA256SUMS-tui
```

**Zero darwin assets reach the release. `linux-x64` and `win32-x64` are
untouched** — both `.vsix` packages and both terminal-client binaries are still
there, including the `.exe`. The run agrees with the local reproduction in every
particular.

**On the manifests, stated as the chain it actually is rather than as a direct
observation.** The `regenerated` lines print only when `sha256sum` succeeded, and
it regenerated from the very directories the listing then enumerates — which
contain no darwin file. Zero darwin lines follows from those two facts. The
assertion itself is made directly by the self-test (`SHA256SUMS drops darwin`,
`SHA256SUMS-tui drops darwin`) and neuter C, which removes the regeneration,
turns it red. The manifest *contents* are not echoed in this run's log.

**And the run proved one thing the local test could not.** The
`reason=no-certificate` in that warning was read from a marker written by
`macos-sign-and-notarize.sh` **on a real macOS runner**, then carried through
`upload-artifact` → `download-artifact` into the `package` job on Linux. The
marker round-trip across jobs and platforms is the part a simulated staging tree
cannot exercise, and it worked on first contact.

#### Three things remain unverified, and all three are EXPECTED

**Written down in advance so whoever cuts the first real tag meets them as
foreseen rather than as surprises.** Unverified-and-anticipated is a different
state from unverified-and-unnoticed, and only the first can be planned for.

**(i) The tag branch has never run.** The guard's failing path — the one that
blocks a release — is selected by `case "$ref" in refs/tags/v*)`. Reaching it
needs a tag push, which was ruled out for this branch. **The self-test drives
that branch by passing `refs/tags/v1.0.0` directly, and that is worth having, but
it is not a tag-triggered run**: it proves the branch logic, not that GitHub sets
`github.ref` to what the guard expects. *What will exercise it:* the first real
`v*` tag. **Expect it to fail loudly if the `MACOS_*` secrets are still absent —
that is the guard working, not a broken pipeline**, and the failure message says
so in as many words.

**(ii) Unsigned path 4 — signed but not notarized — has never run.** It needs a
macOS runner **and** a valid signing certificate, with notarization credentials
missing or incomplete. No run has ever had the first of those. *What will
exercise it:* adding `MACOS_CERT_P12` without the three `MACOS_NOTARY_*` values —
a plausible half-configuration, and exactly the state this path exists to catch.

**(iii) The signed path itself has never run — nobody has ever produced a
`SIGNED-<target>` marker outside a test.** Every release run to date, including
`33921667448`, `33922431985` and `33938839311`, took an unsigned branch, because
the secrets have never existed. The guard's handling *of* a signed marker is
covered by the self-test using a marker the test writes; what has never happened
is the signing script writing one. *What will exercise it:* the first run with
all five secrets present. **Expect the first such run to be the real test of this
whole mechanism** — and note that if it goes green and darwin appears in the
release, that is the design working as intended, with no edit required.

### What a dispatch still did NOT exercise

Recorded here because "release.yml is green" is now true and is easy to
over-read.

**A dispatch is not a tag.** The `Attach to the GitHub Release` step is gated on
`startsWith(github.ref, 'refs/tags/v')` and did not run, so **release creation,
asset upload and the draft flag have still never executed**. The `publish` job is
`if: false` and was skipped by design. Signing and notarization are unexercised
**in substance** — the step ran and took the branch in which it does nothing.

What the run *did* verify, on real runners: the terminal client builds with
`-trimpath` on all three platforms; `verify-vsix.js` passes on all three
(`package gate PASSED` ×3); the three-in-three-out staging assertion executes and
passes — *"staged 3 terminal-client binaries"*, with SHA-256 sums, including
`mochiii-tui-win32-x64.exe`; and `.vsix` checksums are produced.

---

---


### R1.15 CLOSED — 2026-09-17: the target was removed, not the guard relaxed

*Appended after the events it describes. Nothing above this line is edited: a
record is annotated, never rewritten.*

**What the 2026-09-05 ruling left standing.** The ruling said the first release
ships Linux and Windows only. The *machinery* still built three targets, and
`release-signing-guard.sh` fails a tag carrying an unsigned target — so a tag
published **zero assets on every platform**, not a two-platform release. The
ruling was taken and the pipeline could not execute it.

**What changed.** `darwin-arm64` is out of `scripts/release-targets.txt`, out of
`release.yml`'s matrix and both packaging loops, and out of
`stage-runtime.js`'s validation. A tag now **declares two platforms and ships
two**. Measured against the real target set after the change: a `v0.0.2` tag
exits 0 and attaches both `.vsix` files, both terminal-client binaries and both
regenerated manifests.

**Why removing the target rather than relaxing the guard**, since the second is
the obvious move and is wrong. Making a tag behave as a dispatch does — exclude
the unsigned target, warn, ship the rest — **changes when a gate fails**, which
changes what CI guarantees, and leaves a tag claiming three platforms while
shipping two. Removing the target leaves the guard's invariant untouched:
nothing built now needs a signature, so nothing unsigned can reach a release.

**The hazard that created, and how it is closed.** The guard's loop is
`for t in $NEEDS_SIGNING`. Empty, it iterates zero times and would have printed
*"nothing excluded; every target requiring a signature has one"* — reporting
success for a check that inspected nothing. The empty state must now be
**declared** (`signing-required: none`, carrying its own retiring event) or the
guard fails saying it is about to inspect nothing. Both directions were
neutered: declaration removed → exit 1; restored → exit 0 while stating plainly
that it inspected nothing.

**Windows ships unsigned, and that is the accepted cost.** SmartScreen *warns*
where Gatekeeper *kills* — which is why an unsigned Windows build is shippable
and an unsigned macOS one was not. `win32-x64` moves to `required` in
`scripts/release-targets.txt` the day an Authenticode certificate exists, and
the guard starts enforcing it with no other edit.

**What would bring macOS back**, recorded so a return is cheap: Apple Developer
enrolment (BACKLOG **B3**), the five `MACOS_*` secrets, and one line in
`scripts/release-targets.txt`. Nothing was deleted that a return would have to
rebuild — `scripts/macos-sign-and-notarize.sh` is kept and still exercised by 16
of the signing guard's self-test arms, and `protocol/peerauth_darwin.go` is kept
for the same reason.

**A correction to this row's own evidence.** Runs `33921667448`, `33922431985`
and `33938839311` are all on the **fork** `Rav-i24/Mochiii`. None exists
on the canonical `Rav-2007/codeterminal-core`, where `release.yml` has run
exactly once (`31505527398`, tag `v0.0.1`, failed in `package`) — **four runs in
total across both remotes, two of them red.** The citations named ids without
naming a remote, and a later pass reading only the canonical repository concluded
from that the release path had **zero** observations past `package` — which was
wrong, and wrong in the project's own disfavour. Every CI claim names remote, run
id and commit; these did not, and now do.

**A correction to the correction, 2026-09-18.** This paragraph originally named
only `33922431985` and `33938839311`, and the report that prompted it said
`release.yml` had run **three** times. Both omitted `33921667448` — which is
named eleven hundred lines up **this very file**, at (iii) of the
expected-unverified list. The omission happened because the fork was queried for
the two ids this row already cited, rather than asked what it held: a search
shaped by the answer it expected to confirm. And `33922431985` was never the
"first-ever dispatch" this row called it for thirteen days.

The gain from the missed run is substantive rather than bookkeeping.
`33921667448` failed in `package` at `a959945`; `33922431985` passed at
`0925a3d` ten minutes later. That **brackets** the fix — `0925a3d` is not merely
present in a green run, it is the commit that turned a red one green. "Succeeded
twice" was the weaker claim, and it was the one written down.

**A third correction, 2026-09-20 — the sweep the second correction did not do.**
The 2026-09-18 pass removed "first-ever" from the register row and wrote a
paragraph about having been wrong. It did not `rg` the rest of this section for
the same superlative, and the same superlative was there: the parenthesis at the
top of R1.15 said this row was "Opened 2026-09-05, by the first dispatch of
`release.yml` in the workflow's existence." Correcting a claim in the place it
was noticed, and not in the places it was repeated, is the same failure one
level down.

Worse, it was wrong about more than order. `33921667448`'s
`binaries (darwin-arm64)` job **succeeded**, and its log carries the four
warning lines this row quotes as its evidence:

```
$ gh run view 33921667448 --repo Rav-i24/Mochiii --log | grep -i 'macos-sign'
binaries (darwin-arm64)  Sign & Notarize (macOS)  2026-09-04T21:34:48.7640910Z [macos-sign] WARNING: No MACOS_CERT_P12 or MACOS_CERT_P12_BASE64 secret supplied.
binaries (darwin-arm64)  Sign & Notarize (macOS)  2026-09-04T21:34:48.7642160Z [macos-sign] Signing step completed in DRY-RUN mode (unsigned).
binaries (darwin-arm64)  Sign & Notarize (macOS)  2026-09-04T21:34:48.7644090Z [macos-sign] WARNING: darwin-arm64 binaries will remain UNSIGNED.
```

So this row was not merely *cited* to the wrong run — it was **findable ten
minutes before the run it credits**, and the reason it was credited to the later
one is that the later one is the id somebody wrote down first.

**One thing that log shows which nothing in this register recorded.** `Record
signing status` was not conditioned on the target: the same
`darwin-arm64 binaries are UNSIGNED` warning is echoed by the `binaries
(win32-x64)` and `binaries (linux-x64)` jobs as well. Any count of that warning
in an archived log is **three times the number of targets affected**, which is
one. The step is gone at HEAD — `43e17bc` replaced it with a comment block when
`darwin-arm64` left the target set — so this is a note for anyone reading the
three archived fork runs, not a live defect.

### R1.15 AMENDED — 2026-10-17: darwin-arm64 returns as the terminal app only

*Appended, like the section above; nothing earlier is edited.*

**The ruling, amended by the owner on 2026-10-17:** the macOS **terminal app**
ships, unsigned, through the one-line installer. The macOS **VS Code package**
stays deferred until the signing secrets exist.

**Why the original reason does not reach the installer.** The ruling rested on
Gatekeeper killing a *downloaded* unsigned Mach-O, and that kill is keyed on the
`com.apple.quarantine` attribute. Browsers and apps that opt in set it; `curl`,
which `install.sh` uses, does not, and the installer clears it from what it
unpacks anyway. Go signs darwin/arm64 binaries ad hoc, which is all an
unquarantined binary on Apple Silicon needs to run.

**How it is held to that:** release.yml's `smoke` job installs with the real
installer on a `macos-latest` runner and runs the app. It checks the version, the
model download, a real index (the CGO helper and onnxruntime on macOS) and an
answer through a stand-in provider, before any tag can draft a release. That is
the first time the helper has run on macOS at all.

**In the machinery:** `scripts/release-targets.txt` gained a fourth column,
`ships`. darwin-arm64 is `none` for signing and `bin` for ships, so it is built
into an install archive and never into a `.vsix`. `scripts/target-parity.sh`
enforces the split: the `.vsix` loop and `stage-runtime.js` against the
`vsix+bin` targets, everything else against all of them.

**Left open:** the `.vsix` for darwin, Intel Macs (no onnxruntime build exists),
and the Authenticode question for Windows, all unchanged.

## R1.16 — A gate whose expected count is derived from the list it validates

**What it is.** SEVEN gates in this repository compute "how many things should I
have inspected?" from the very list that decides what they inspect. Such a gate
detects a *missing* member and cannot detect a *removed* one, because removing
it changes the expectation by exactly as much as it changes the reality.

**Widened 2026-09-05 → 2026-09-09 → 2026-09-12, two to five to seven.** The
seven:

| # | Instance | What it cannot see |
|---|---|---|
| 1 | `platformcoverage_test.go`'s floor of 20 against 73 suites | a deleted suite |
| 2 | `scripts/fuzz.sh`'s `TARGETS` | a row deleted from `TARGETS` |
| 3 | the ratchet's empty-floors abort | fail-closed by luck (`set -u`), not design |
| 4 | the ratchet's partial output-shape parser | a third `go test -cover` output shape |
| 5 | `badserver` / `fakelsp` mode switches | a deleted mode takes its coverage with it |
| 6 | **`make check` vs CI as two unreconciled enumerations** | a check present on one side only |
| 7 | **the ratchet's vanished-floor sweep** | **anything, in CI — it never ran there** |

**#7 IS THE FIRST INSTANCE WHERE A CORRECT-SOUNDING COMMENT WAS THE CONCEALMENT.**
The sweep sat behind `if [ $# -eq 0 ]` with the note *"Only checkable on a full
run; a partial run legitimately does not visit them."* Every word of that is
defensible and the conclusion was wrong: CI invokes the script as
`coverage-ratchet.sh ${{ matrix.module }}`, so the guard was false in every CI
run this repository has ever produced. The other six were found by noticing a
number; this one could only be found by comparing an invocation against its own
justification. A comment that explains why a gap is acceptable is harder to
audit than a gap with no comment at all, because it answers the question before
it is asked.

**#6 is the structural one**, and it is the reason the other instances kept
appearing: `make check` and the workflows were two hand-maintained lists of what
to check with nothing comparing them, so a check could exist on one side and be
believed to exist on both. `scripts/gate-parity.sh` now derives both sides and,
critically, **fails when a manifest entry names a script that no longer exists**
— the deletion case, without which it would be instance #8.

**THE ADJACENT CLASS, AND ITS SHARPEST INSTANCE: a gate whose own printed remedy
does not work.** `scripts/lint.sh` printed
`GOTOOLCHAIN=go1.25.13 go install github.com/timakin/bodyclose@latest` as the fix
for a missing linter. Measured 2026-09-09: **that command fails**, and so does a
bare install, and so does `GOTOOLCHAIN=auto`. The gate was therefore
**un-bootstrappable from a clean machine** — and it passed locally anyway,
because the binaries had been installed on 2026-08-04 and `command -v` cannot
tell a five-week-old tool from a current one. A remedy that has never been run
is not a remedy; it is a guess in an error message. Every printed remediation in
`lint.sh`, `errcheck-ceiling.sh` and `govulncheck.sh` has now been executed and
verified.

The general form, stated once so a third instance is recognisable:

> A vacuity floor derived from the target set is not a floor. It proves the
> gate ran; it cannot prove the set is still the right set. A real floor is
> either an independently-derived count, or a bidirectional correspondence
> against a source the list does not control.

**THIS CODEBASE HAS BEEN FINDING THIS CLASS REPEATEDLY WITHOUT NAMING IT.**
Each of the five was fixed or noted locally, in its own file, by whoever hit it
— and none of them referred to any other. `scripts/coverage-ratchet.sh` even
carries the CURE (its vanished-floor sweep: "a floor whose package vanished is a
gate that silently stopped gating") without anyone generalising it to the other
four. A class rediscovered five times at five sites is not five bugs; it is one
missing abstraction, and the cost of not naming it is that the sixth instance
will also be found by accident.

Five instances:

1. **`clients/tui/platformcoverage_test.go:80`** — the floor is `inspected < 20`
   while 73 suites carry the tag. Two documents and commit `3c217f2` all
   described it as asserting on 73. **The anti-drift property is real but comes
   from somewhere else**: two bidirectional loops (every listed suite must carry
   the tag; every `//go:build linux` file must be listed) check the list against
   the source tree, which the list does not control. The count is nearly
   decorative. Corrected in the documents on 2026-09-05.
2. **`scripts/fuzz.sh`** — `TARGETS` is a hand-edited array of
   `module:FuzzName` strings. A listed target that no longer exists **is**
   caught (`status=1`, "no such fuzz target"), and I over-stated this gap once
   before correcting it: the gate is stricter than I first said. What it cannot
   catch is rows being *deleted from the array*, which shrinks
   `${#TARGETS[@]}` so the run reports "N of N" and exits 0. Its only vacuity
   floor is `ran == 0` — a floor of **one**. It has no equivalent of the TUI
   test's bidirectional loops.

**Why deferred.** The fix for the fuzz gate is known and small — derive
`TARGETS` from the source (`grep -rn '^func Fuzz' <module>`) instead of hand
editing it, which supplies exactly the missing property: the list stops being
its own source of truth and starts being checked against the code. It is
deferred because it is a **gate change during an audit that is using that gate**,
and changing a measuring instrument mid-measurement costs more than it buys.
The TUI instance needs no code change at all; its property is already sound and
only its description was wrong.

**Blast radius.** Bounded and specific, not general. For the fuzz gate: someone
deleting targets from `TARGETS` — to quiet a flaky run, or during a refactor
that moves a fuzz function — leaves CI reporting a clean fuzz pass over a
smaller surface, with the reduction visible only in a number nobody compares
across runs. The eighteen targets are the only thing fuzzing the parsers, the
wire formats and the proxy's routing. For the TUI instance: none, today — the
loops hold.

**Pinned by.** **Nothing, for the class.** `platformcoverage_test.go`'s two
bidirectional loops pin *that* instance's real property. No test anywhere
asserts that `scripts/fuzz.sh` inspects the number of targets the source
defines, and no test asserts the general form. This row is a coverage gap and
says so.

**Trigger.** Any of: a fuzz target being removed from `TARGETS` in a commit that
does not also delete its `func Fuzz`; a third instance of the form being found;
or the next change to `scripts/fuzz.sh` for any reason, at which point deriving
the list costs a few lines and should just be done.

---

### Instances 3 and 4 — the two adversarial harnesses (added 2026-09-09)

`daemon/mcp/testdata/badserver/main.go:65` and `daemon/testdata/fakelsp/main.go`
each dispatch on a mode string in a `switch` that is its own source of truth.
`log.Fatalf("badserver: unknown mode %q", mode)` **fails closed on a typo** —
the good half — but **deleting a case deletes that adversarial scenario's
coverage silently**, because the only thing that knows the mode existed is the
test that names it, and a deleted mode is normally deleted alongside its test.

These two matter more than their size suggests: they are the instruments that
drive boundaries 6 and 7 (11 and 12 modes, 40 tests). A gate that measures the
product is one thing; a *measuring instrument* that can lose a scenario without
saying so silently narrows every conclusion drawn from it.

### Instance 5 — the coderefs opt-in marker (added 2026-09-09, PARTIALLY MITIGATED)

`scripts/docs-coderefs.sh` enforces only documents carrying
`<!-- coderefs: enforced -->`. A document that DROPS the marker leaves the gate
with no error. Listed as an instance and as **partially mitigated**, because the
gate prints its own scope every run ("37 reference(s) resolve, across 4 enforced
document(s); 162 reference(s) in 15 unenforced document(s) NOT checked") — so
the loss is visible to anyone comparing two runs, and invisible to anyone
reading one. That is better than the other four and still not a check.

**Its known blind spot bit on 2026-09-09 and is worth recording**, since it is
the reason instance 5 is only partial: the gate cannot catch a reference whose
line MOVED inside a file that is still long enough. Three references in
`docs/DECISION_MEMO_2026-09-04.md` had drifted (547→567, 687→707, 595→615) and
the gate was green throughout. Fixed the same day; the gate did not find them, a
reconciliation did.

## R1.17 — An ambiguous request body is refused with a message about something else

**What it is.** After `026fe48`, a request body naming two request types —
`{"undo":true,"edit":{...}}` — is correctly refused instead of being dispatched
by declaration order into the destructive handler. But the refusal it gets is
the fall-through to the prompt path, so the client is told **`"prompt is
empty"`**. That is true and useless. The client asked an ambiguous question and
is told it asked no question at all.

**Why deferred.** Deliberately, and the reasoning is the fixed file's own. The
refusal was made *identical* to the one a duplicate-key body already receives,
because both are the same judgement — "this body has no single meaning" — and
`daemon/requestfields.go` warns in its own header that "two predicates claiming
the same thing is how the two drift apart". Giving the new case a distinct
error would put one rule in two places, which is the defect that file exists to
prevent. **The improvement is real but it is not this fix's to make**: the fix
that gives ambiguity a proper message must change the duplicate-key case too,
so that one rule keeps one answer. That is a separate, wider change to the
dispatch contract and it belongs in its own commit.

**Blast radius.** Diagnostic only, and small. No wrong action is taken — the
destructive path is closed, which was the defect. A client author debugging a
malformed request is sent looking at their prompt field instead of at their
duplicate discriminator. The shipped clients cannot produce this body: every
message `protocol` defines carries exactly one discriminator, verified by
`TestDispatch_OneDiscriminatorStillRoutes`.

**Pinned by.** `daemon/dispatch_ambiguous_test.go` —
`TestDispatch_TwoDiscriminatorsNeverReachTheDestructiveHandler` (7 rows) pins
the *refusal*, asserting the file on disk is unchanged and no
`"applied":true` is returned. **Nothing pins the message**, deliberately: a
test asserting `"prompt is empty"` would make this rough edge a contract and
make the eventual fix look like a regression.

**Trigger.** A client author or user reporting confusion at the message; or any
work on the duplicate-key refusal path, which must fix both together.

---

## R1.18 — Non-UTF-8 source files are embedded with U+FFFD, and nothing says so

**What it is.** Text on its way from the daemon to the embedder helper crosses a
JSON socket, and `encoding/json` replaces every invalid UTF-8 byte with U+FFFD —
in **both** directions, silently, returning a nil error every time. Measured:
raw `0x93`/`0x94` in the wire body, a raw truncated `e2 82`, a raw lone
surrogate `ed a0 80`, and an escaped `\ud800` all arrive as U+FFFD.

The daemon's only content filter before that point is `sniffBinary`
(`daemon/chunker.go:290`), a NUL-byte sniff over the first 8 KiB. A
Windows-1252 or Latin-1 source file contains no NUL, so it is not "binary": it
is indexed, chunked, and embedded — with replacement characters where its
punctuation and accented letters used to be. The vectors are computed from text
the file does not contain.

**Why deferred.** The fix — reject invalid UTF-8 in `Embed`, or transcode it —
is five to twenty lines, and neither variant is obviously right. Rejecting turns
a currently-indexed file into an unindexed one, which is a **retrieval-coverage
regression** for exactly the users this affects. Transcoding requires guessing an
encoding, and a wrong guess produces confidently wrong text rather than visible
mojibake. Both change what gets embedded for real workspaces, so both need their
own measurement against the retrieval evals rather than a patch. Recorded now
because the alternative is that it stays invisible.

**Blast radius.** Quality, not security, and bounded to non-UTF-8 files. No
secret is exposed and no process is harmed; retrieval is simply worse on those
files than the index implies, and **the degradation is invisible from every
side** — no warning, no degradation notice, no log line. It surfaces as "search
is bad on this one repository" with nothing to attribute it to. Most likely on
codebases with a long history, vendored third-party text, or non-English
comments written before the project moved to UTF-8.

**Pinned by.** Nothing asserts the corruption is absent, because it is present.
`helper/embedleak_test.go`'s
`TestEmbed_TheWireEncodingIsWhatStopsTheTokenizerPanic` pins the *substitution
itself*, since the same behaviour is what keeps the tokenizer alive (R1.19) —
so the mechanism is characterised even though the consequence is unguarded.
`TestEmbed_InvalidUTF8WithoutNULIsNotFilteredAsBinary` records that the daemon's
filter does not stop these bytes.

**Trigger.** Any change to the wire encoding between daemon and helper (which
would change or remove the substitution); or any report of degraded retrieval on
a codebase that is not uniformly UTF-8. The second is the one to watch for,
because it will not arrive labelled as this.

---

## R1.19 — Two tripwires guard a protection nobody designed, and one goes red on good news

**What it is.** The helper process stayed alive on invalid UTF-8 only because
`encoding/json` substitutes U+FFFD. `sugarme/tokenizer` v0.3.0 **panics** on
those bytes — four of ten hostile inputs, two signatures, zero errors returned —
and until `2a1c948` nothing in `helper/` recovered from a panic, so reaching
that code would have ended the process rather than the connection.

`2a1c948` added the recover, so the crash is now survivable regardless. But the
underlying pair of facts is still load-bearing for *how much* that matters, and
both ends are now pinned:

| test | fails when | what that means |
|---|---|---|
| `TestEmbed_TheWireEncodingIsWhatStopsTheTokenizerPanic` | `encoding/json` stops substituting | The recover becomes the **only** guard; R1.18's corruption also disappears |
| `TestHandleConn_NoWirePathDeliversInvalidUTF8` | any wire path delivers raw invalid UTF-8 | Same, from the helper's side |
| `TestEmbed_TokenizerPanicsRatherThanErroringOnInvalidUTF8` | the tokenizer **stops** panicking | **GOOD NEWS** — the dependency can be dropped |

**Why deferred.** There is nothing to fix. This row exists so the third test's
failure is not misread.

**Blast radius.** None directly. The risk this row manages is **a correct test
being deleted by whoever it inconveniences.** A red test whose message says
"this is an improvement" is still a red test in someone's CI at 6pm, and the
cheapest way to make it green is to delete it — which would also delete the
record of why the recover exists.

**Pinned by.** The three tests above. Each carries its explanation in its own
failure message, not only here, because the register is not what a failing build
puts in front of you.

**Trigger.** A `sugarme/tokenizer` upgrade; a Go release changing
`encoding/json`'s invalid-UTF-8 handling; or any change to `helperproto`'s wire
format. On any of those: re-measure, then simplify rather than delete.


## R1.20 — A model-supplied tool name reaches a client-facing string unbounded

**What it is.** When the model asks for a tool by a name that does not parse as
`<server>__<tool>`, the raw name is echoed back to the user so the refusal names
what was refused. `daemon/agentloop.go:678` bounds it for `ToolActivity.Tool`
via `truncateForClient`. The same string also travels into `decision.reason` and
from there into the refusal `Detail`, where nothing bounds it.

**This row exists because the code said so first.** The comment at
`daemon/agentloop.go:674` names this exact gap and calls it "a pre-existing
exposure noted rather than widened". It had never reached the register, so it
was a fact known to one file. A third instance of the same class — the audit
log's `server` field — was found this pass by measurement, not by reading that
comment, which is the argument for the row.

**Why deferred.** The fix is a one-line bound, but the right bound is a question
about `decision.reason`'s other callers, which carry text that is not a tool
name and for which 128 bytes may truncate something a user needs. Bounding the
wrong string is how a refusal stops explaining itself.

**Blast radius.** A pathological name inflates one refusal message to the client.
It is not durable, does not egress, and the client renders it through
`sanitizeText`. Low.

**Pinned by.** **NOTHING. This row has no test.** The audit-log sibling is pinned
by `TestSentinel_ToolAuditBoundsAnUnparseableToolName`; this instance is not, and
saying so is the point of the field.

**Trigger.** Any change to `decision.reason`'s construction, or any report of an
oversized refusal message. Also: if a fourth instance of the class turns up, the
class is the defect and the three sites should be fixed together.

## R1.21 — Warn mode's "secret-free" record confirms a guessed value

**What it is.** `warnmode.jsonl` records, per fire, a note (`len=41
bits_per_char=5.11`, or `keyword=api_key value_len=20`) and an indicator —
`daemon/chunkscrub.go:236` returns `"sha256:" + hex[:8]`, a 32-bit prefix.

Measured: given only that record and a candidate, the true value is accepted and
39 same-shape candidates are rejected. That is an oracle by definition.

**THE DISTINCTION IS THE FINDING, AND COLLAPSING IT WOULD BE WRONG.** The file
does **not** disclose the secret. `valueIndicator`'s doc says "the value is not
recoverable from it" and that is **true**. What is narrower than it reads is
"secret-free note": not recoverable and not verifiable are different properties,
and the record provides the second while the phrase suggests neither. Filing this
as "warnmode.jsonl leaks secrets" would be false, and would get a real finding
dismissed.

**Why deferred.** It only bites where the value is guessable — a small space, a
known format, an enumerable set — and it needs read access to a file that is
0600 inside a 0700 directory. The realistic paths are backup exfiltration, log
shipping, or a shared host. Against that, the indicator is what makes the
fire-rate data usable: it is how the same value is recognised across lines, which
is the entire measurement warn mode exists to produce. Removing it would end the
measurement to close a channel that needs a prior guess.

**Blast radius.** Confirmation of an already-held candidate, per fire, locally.
No disclosure, no egress.

**Pinned by.** `TestSentinel_WarnNoteAndIndicatorConfirmAGuessedValue` (the
oracle, with 39 rejected candidates as its floor) and
`TestSentinel_IndicatorSearchSpaceIsThirtyTwoBits` (the 32 bits, so the severity
argument rests on a measured number). `TestSentinel_WarnSinkRecordsNoSecretMaterial`
holds the separate no-plaintext claim.

**Trigger.** The Design B/C decision, which ends warn mode and takes this record
with it. Or: any proposal to widen the note, ship these files off-box, or relax
their permissions — any of which turns a local confirmation channel into a remote
one. **This trigger is a strong one precisely because D5 is already scheduled;
contrast R1.20's, which depends on someone noticing an oversized message.**


## R1.22 — The scrub protects turn N, and turn N+1 sends the same bytes unscrubbed

**What it is.** `scrub` runs on the typed prompt before it goes to the provider,
so turn N is clean. The RAW prompt is then persisted by
`daemon/server.go:707`, returned to the client in
`HandshakeResponse.PersistedHistory`, sent back by the client on the next turn,
and placed into the outbound messages by `daemon/history.go:136` — which does
not scrub, because the control lives one layer up.

Measured, not inferred: with a planted AWS key, `PersistedHistory` carried it
(2 turns), the provider-bound messages carried it (4 messages), and `turns` and
`turns_fts` each held one row containing it.

**THIS IS NOT A FOURTH LEAK. IT IS THE PREDICTION PER-SINK PLACEMENT MAKES.**
Scrubbing at the point of egress means every new consumer of the raw prompt is a
new place to remember, and the one that gets forgotten is the one nobody
enumerated. That is what happened.

**CORRECTION, 2026-09-09: THIS ROW WAS OPENED FIVE DAYS BEFORE I FILED IT, AND
I FILED IT AS THOUGH IT WERE NEW.** It is item 1 of
`docs/DECISION_MEMO_2026-09-04.md`, written 2026-09-04, in more detail than this
row had, with worked before/after transcripts and a stated recommendation. I
re-derived it from scratch on 2026-09-08 and noticed the duplication only on
2026-09-09 while reconciling. Two further corrections follow from that:

- The original "Opened 2026-09-08" was wrong and is fixed above.
- I characterised the fix shape as "a design decision, not a patch". **The memo
  argues the opposite and recommends FIX**, on the ground that the daemon has
  ALREADY decided this string does not go to the provider — sending the same
  bytes a minute later is "the same policy, not applied", not a second policy
  question. That argument is better than mine and it is five days older.

**THIS IS THE THIRD TIME IN THIS PASS I HAVE REBUILT SOMETHING THAT EXISTED.**
The others: `proxy/logging_test.go` (a better secret-scan than the one I started
writing) and `mcp/testdata/badserver` + `testdata/fakelsp` (two hostile harnesses
and 40 adversarial tests, which I had recorded as "no adversarial input has ever
been constructed"). Nothing in my method looks for prior art first, and three
instances in one pass is a method defect, not three coincidences.

**Why it is PENDING and not deferred.** Nobody has decided, and more precisely
**nobody has been asked** — see the memo's own delivery-status note. There is a
real trade behind it and it is not mine to settle: scrubbing at ingest means
retrieval cannot match on a secret the user pasted. My reading, recorded so the
decision has something to push against — the lexical tier is the only one that
genuinely loses, the workflow it serves ("find where I pasted this key") is
better served by grep than by an index that persists the key, and the common
case (a pasted config block where the key's SHAPE matters and its VALUE does
not) survives, because `[REDACTED:aws_access_key]` preserves the shape. The
carve-out I would argue for is the in-process retrieval query, which never
leaves the machine and is never stored.

**Blast radius.** Every persisted turn containing a secret-shaped string reaches
the provider on the following turn, indefinitely, until the workspace history is
cleared. This is the only row in this register whose blast radius includes
egress.

**Pinned by.** `TestSentinelRow7_PersistedPromptIsStillRaw_TRIPWIRE`, which
asserts TODAY's behaviour and **goes red when the fix lands**. Its failure
message says so, because a tripwire that reads as a regression gets reverted.

**Trigger.** Any decision on ingest-vs-sink scrubbing; any new consumer of
`PersistedHistory`; or a fifth consumer of the raw prompt appearing. **Also
unresolved and deliberately not guessed: whether existing `memory.db` files need
migrating.** Every already-persisted secret keeps returning through history
until the workspace is cleared, and that is a data decision with user-visible
consequences.


## R1.23 — Five goroutine layers parse untrusted process output with no recover

**What it is.** `recover()` is per-goroutine. `handleConn`'s backstop
(`daemon/server.go:289`) covers only what runs on the connection goroutine. Five
layers that read or decode bytes from an untrusted subprocess do not:

| Layer | Location |
|---|---|
| Lane B connect fan-out | `daemon/mcpruntime.go:206` |
| SDK stdio decoder loop | `go-sdk@v1.7.0/mcp/transport.go:461` |
| SDK `readIncoming` | `go-sdk@v1.7.0/internal/jsonrpc2/conn.go:259` |
| SDK per-request async handler | `go-sdk@v1.7.0/internal/jsonrpc2/conn.go:683` |
| os/exec stderr copier | `daemon/mcp/stdioclient.go:166` |

**Measured: `grep -rn "recover()"` over the SDK's `mcp/` returns nothing.** The
dependency has no panic containment anywhere.

**THIS CORRECTS A CLAIM I PUBLISHED.** The process-asymmetry table said Lane B
`CallTool`/`ListTools` were "covered transitively by `handleConn` — same
goroutine". They are not. The SDK decodes the hostile server's stdout on its own
goroutines; `CallTool` only *awaits* what a different goroutine produced. The
error was in the safe-sounding direction, which is the worse one.

**Why deferred.** The daemon half (`mcpruntime.go:206`) is ~5 lines and needs no
pass. The four SDK layers cannot be fixed from outside the dependency; the
honest options are a vendored patch, an upstream issue, or acceptance.

**Blast radius.** Daemon process death, dropping every connected client. Bounded
in likelihood by input validation that is genuinely good on both boundaries —
message caps, name validation, description sanitisation, timeouts — so this is a
containment gap, not an input gap.

**Pinned by.** **NOTHING pins the SDK layers.** Nothing can, without an input
that panics them, which is R1.23's own open question.

**Trigger.** An SDK upgrade; any unexplained daemon exit with a Lane B server
configured; or a fuzz campaign finding a panicking input. **The middle one is
weak** — an unexplained exit is exactly the event least likely to be reported
with enough detail to reach this row.

## R1.24 — The LSP header read is unbounded

**What it is.** `readHeaders` (`daemon/lsp_bridge.go:488`) validates
`Content-Length` — absent, negative, or over `maxLSPMessageBytes` ends the
stream — so the BODY is bounded at 8 MiB. The header block is not.
`daemon/lsp_bridge.go:491` calls `out.ReadString('\n')`, which grows a buffer
until it finds a newline or EOF. A server emitting megabytes with no newline
grows it without limit; a server emitting endless short header lines never
reaches the blank line that ends the block.

**Same shape as a bug this repo already fixed.** `prefixWriter` was capped for
exactly this reason, and its comment says so: "megabytes with no newline in
them — and a buffer that only drains on a newline would grow without limit".
That reasoning was applied to MCP stderr and not to LSP headers.

**Why deferred.** Read-only reconnaissance; constructing the input would have
meant writing a `fakelsp` mode, which was out of scope. It is one mode and one
test.

**Blast radius.** Unbounded allocation in the daemon, driven by a language
server. **Reachability is the open question**: gopls is trusted-by-selection
(`serverCommand` is a typed switch over three fixed binaries), so this needs a
compromised or buggy gopls rather than a hostile repo.

**Pinned by.** **NOTHING.** Not measured, not tested; predicted from a read.

**Trigger.** Any work on `lsp_bridge.go`'s framing; an LSP server upgrade; or
the boundary-7 pass if it is scheduled. **Strong** — the first two are ordinary
maintenance that will happen.

## R1.25 — LSP teardown kills the process, not the process group

**What it is.** `LSPServer.Close` (`daemon/lsp_bridge.go:530`) closes stdin and
immediately calls `Process.Kill()`. There is no grace period and no group
signal. `daemon/mcp/stdioclient.go` does the opposite deliberately: close stdin,
wait `stopGrace`, kill, re-wait, then `group.killAll(pid)` **unconditionally** —
with a comment explaining that a server can hand a child its stdout and exit,
and that waiting for the parent then stopping "reports success while the child
it left behind keeps running".

gopls spawns `go` subprocesses. The same orphan argument appears to apply and
the same defence is absent.

**Why deferred.** The consequence is **UNMEASURED**. Establishing it needs a
process-tree observation under a real gopls call, which is a writing probe.

**Blast radius.** Orphaned toolchain subprocesses surviving daemon shutdown.
Resource leak, not a privilege or data issue. Lower than R1.23 and R1.24.

**Pinned by.** **NOTHING for LSP.** The MCP sibling is pinned by
`TestTeardownReachesWhatTheServerSpawned`, which is the model for what the LSP
test would look like and the reason this row is cheap to close.

**Trigger.** Any report of stray `gopls` or `go` processes after a daemon exit.
**FLAGGED WEAK, for the same reason as R1.23's middle trigger:** nobody
correlates a stray process with a daemon that exited an hour ago, and no gate
watches for it. If this row is ever closed it will be closed by someone doing
the work, not by the trigger firing.


## R1.26 — helper is outside every cross-platform check, and cannot join one

**FIXED 2026-10-19.** The premise below no longer holds: helper does not link
`onnxruntime_go`. `helper/internal/ort` loads ONNX Runtime at run time (purego
on macOS and Linux, LoadLibrary on Windows) and calls its C API through the
function table, so the module has no cgo and joined `CROSSVET_MODULES` and the
Windows arm of `make standalone` the same day. Every table position and enum
value it passes is re-derived from the pinned 1.26.0 header by
`TestTheTableIndicesAreTheHeaders` and `TestTheEnumValuesAreTheHeaders`, and
`TestTheBindingComputesTheGoldenVectors` holds it to the old binding's vectors,
bit for bit on the machine that wrote them. The record below is kept as it was.

**What it is.** `make crossvet` compiles five modules for `windows` and `darwin`;
CI's `cross` matrix runs four on a real Windows runner. **`helper` is in
neither**, and unlike `proxy` — which was simply left out for no stated reason
and joined on 2026-09-09 at zero cost — helper cannot be added.

It links `onnxruntime_go`, which is CGO-only and build-constraint-gated. A
cross-target vet reports `build constraints exclude all Go files`: a message
about the ONNX bindings, not about our code, and one that no amount of care in
`helper/` changes.

**The consequence, stated plainly.** A platform-specific symbol in a helper test
— the exact defect that broke `cross (windows-latest, daemon)` on 2026-09-09,
where `syscall.Mkfifo` sat behind a `runtime.GOOS` skip that cannot save a
compile-time symbol — **would be caught by nothing, anywhere.** Not `crossvet`,
not CI, not a developer.

**Why deferred.** There is no fix that is not a lie. Adding helper to
`CROSSVET_MODULES` produces a failure about ONNX on every run, which trains
people to ignore it. A CGO cross-toolchain for two platforms nobody here can
test on buys a compile check at a maintenance cost far above what it returns.
Building helper natively on a Windows runner is possible in principle and needs
an ONNX Runtime for Windows plus a working CGO setup there — real work, for a
module whose platform surface is small.

**Blast radius.** Bounded by how little platform-specific code helper has: it is
a socket server and a tokenizer, with no `//go:build windows` files at all
today. The risk is that the number is small **and unwatched**, so it can grow
without anyone noticing.

**Pinned by.** **NOTHING, and nothing can be.** This row exists in place of a
gate, which is the honest option rather than one that appears to cover it.

**Trigger.** Any `//go:build` line appearing under `helper/`, or any use of
`syscall.` in a helper test. **Both are greppable in one command and neither is
gated**, which is the weakness of this trigger and is stated rather than dressed
up: it fires when somebody thinks to look.


## R1.27 — The sandbox's confinement tests run only on a host CI relaxed for itself

**What it is.** `.github/workflows/build.yml` runs
`sudo -n sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` before the
daemon tests. Without it `bwrap` cannot create a user namespace on
`ubuntu-latest`, the confinement tests skip, and `daemon/mcp` coverage falls
through its 91.0 floor — which the workflow already records.

**What changed on 2026-09-12, and what did not.** The REFUSAL path is fixed:
`TestEveryUnrunnableSandboxRefusesWithAReason` used to assert the WorkspaceRoot
message unconditionally, so it was green here and **red for every developer on a
stock Ubuntu 24.04**, where the restriction is the default. It now selects its
expectation from `BwrapUsable()`, and `TestBubblewrapRefusalOnAnUnusableHost`
stubs the probe to assert the unusable-host refusal deterministically everywhere.

**What did not change:** the tests that check bwrap *actually confines* need a
real user namespace. A stub cannot answer "did this process see the host's
`/proc`". Their only execution anywhere is on that runner, after that line.

**Why deferred.** The alternative is no execution at all. Skipping them in CI
would make CI the second environment in a row where the sandbox is never
exercised, which is how `--nosuid` survived two green campaigns marked
CONFIRMED. Relaxing a sysctl on a VM destroyed minutes later is the cheaper risk.

**Blast radius.** The sandbox's confinement claims rest on one environment that
no developer reproduces by default. If the relaxation silently stopped working,
`MOCHIII_REQUIRE_SANDBOX=1` turns the skip into a failure — that tripwire is
the thing standing between this row and a silent loss of all confinement
coverage.

**Pinned by.** `requireBwrap`'s `MOCHIII_REQUIRE_SANDBOX` branch, set for
daemon in `build.yml`. Not a test of the sandbox — a test that the *sandbox tests
ran*.

**Trigger.** Any change to that workflow step; a runner image that blocks the
sysctl; or a decision to test confinement in a container that does not need it.
**This trigger is reasonably strong** — the tripwire fires automatically rather
than waiting for someone to notice.

## R1.28 — daemon's timing assertions were inline literals — **NARROWED 2026-09-12, NOT CLOSED**

**What it was.** `clients/tui/testpolicy_guard_test.go` enforced this project's
timing policy structurally, but scanned `os.ReadDir(".")` — its own package only
— and its own doc named what it could not catch: *"a timing assertion written
inline with no named constant (`if elapsed > 16*time.Millisecond`)"*. Every
`daemon` instance was exactly that shape.

**What changed (Task 6).** `daemon/timingliterals_test.go` is a second guard,
repo-wide rather than package-local. Its rule: in a comparison where one side is
a measured duration (`elapsed`, or `time.Since(...)`), the bound must reference
at least one identifier. `2*timeout`, `grace/5` and `lspCallTimeout` pass;
`2*time.Second` does not. **An identifier has a definition to read and a
derivation to audit; a literal has neither.** All **17** comparison sites it
found were converted, across `daemon`, `daemon/mcp` and `proxy`.

**WHAT THE ROW NO LONGER CLAIMS.** "Guarded by nothing" is now false, and
"roughly fifteen inline literals" is now zero. The guard is **static**: it
parses source and reaches the same verdict on every machine, so unlike the
failure mode this row was opened about, it **cannot be re-run into green**.

**WHAT REMAINS OPEN, and it is the larger half:**

1. **A derived bound is auditable, not correct.** The guard checks that a bound
   names something. It cannot check that the something is the right thing, or
   that the multiple is defensible. `16*callBudget` and `1600*callBudget` are
   equally acceptable to it.
2. **One converted bound is stated, not derived, and the guard cannot tell.**
   `alreadyCancelledCeiling` (`daemon/cancellation_test.go:54`) is a named
   `2 * time.Second` with a paragraph explaining that there is nothing to derive
   it from. That reasoning is recorded and, I think, right — but the guard
   passes it for the same reason it passes a genuinely derived bound, so the
   distinction lives only in a comment.
3. **The guard does not make an existing assertion stable.** It prevents the
   class from growing. Seventeen bounds that were arbitrary are now seventeen
   bounds that are derived, which is better evidence and not a stability
   measurement — none of them has been run on a loaded shared runner.
4. **Sleeps are out of scope.** `time.Sleep(cteCancelAfter)` is a
   synchronisation device, not an assertion, and the guard deliberately does not
   look at it. A test that synchronises by sleeping is still fragile in the way
   this row describes.

**Pinned by.** `daemon/timingliterals_test.go`, plus `TestTimingGuardCanStillFail`
in the same file — a fixture with a known answer, added **because the guard
initially passed green with its detector blinded**. Both vacuity floors (321
files, 25 comparisons) count what was *inspected*, and a blinded detector still
inspects everything. This is the third instance in this pass of a gate whose
floor proves it ran rather than that it works.

**Blast radius, revised.** Was "a CI failure diagnosed as flake". Now: a bound
whose derivation is wrong reads as audited, because it names an identifier. That
is a smaller radius and a quieter one.

**Trigger.** The first daemon timing failure on a shared runner — which has now
become *informative* rather than a coin toss, because every bound names the
quantity it was derived from and the failure message prints it. If that failure
arrives and the named derivation turns out not to justify the multiple, revisit
residuals 1 and 2 together.

**A prediction on record, and how it scored.** This row predicted
`lexicalbound_test.go` (three `elapsed > time.Second` sites) and
`retry_test.go`'s lower bound as the likeliest to fail first. **All four were
real**, and the lower bound was the sharpest call — it is the one that fails on a
*faster* machine. **The prediction also said "roughly fifteen" and named two
files; the measurement found 17 sites across seven files**, including
`proxy/integration_test.go`, which is a different module and was not considered.
Right about the instances it named, wrong about the extent, which is the ordinary
failure of predicting from the files one happens to have read.

## R1.29 — An opaque secret the model writes into a third-party tool's arguments — **OPEN, narrowed 2026-11-20**

**What it is.** A third-party (Lane B) MCP tool receives arguments the model
wrote. Found live on 2026-11-19: a key the model put there was shown in the
approval prompt and sent as-is when approved. The owner decided on 2026-11-20
to close what can be closed, in three layers, each on the arguments before the
approval prompt, its `ArgumentsSHA256` binding, the audit record and the call:

1. **Shapes** (`daemon/mcpargscrub.go`, `scrub()`): every recognisable key
   format is redacted, in JSON values and keys alike.
2. **Exact values** (`daemon/lanebcred.go`): a call carrying a credential this
   machine holds -- the provider key, an MCP server's stored key, the GitHub
   token -- raw, base64, hex, url-escaped, reversed or as a long fragment, is
   REFUSED before anyone is asked, as `web_search` and `web_fetch` already were.
   Not turned off by `--no-scrub`.
3. **Names** (`daemon/mcpargscrub.go`, the name rule): a value of 8 or more
   characters whose own name says it is a secret -- a JSON key or a
   `NAME=`/`NAME:` in text ending in password, passwd, secret, api key, access
   token, auth token, private key or credentials -- is redacted. Placeholders are
   not, and in text only a value with a digit or 16 characters is.

**What is left.** A value with no known shape, that this machine does not hold,
written without a secret-like name: for example an opaque database password the
model read from a file that is not secret-named and then quoted in prose. It
reaches the approval prompt as text, and the prompt is the control. Files named
like secrets (`.env`, key files) are already refused by the read tools
(`editapply.MatchesSecretName`), which keeps the commonest source away from the
model in the first place.

**Why not entropy.** Measured on this repository's chunks and rejected: it fired
on a third of them with no true positive at any threshold
(`docs/CHUNK_SCRUB_FIRE_RATE.md`). On a tool's arguments a false positive is a
broken call -- a redacted pagination token -- so the bar is higher there, not
lower.

**Pinned by.** `TestAThirdPartyToolNeverSeesASecretTheModelWrote` (shapes, with
the server's own digest of what it received),
`TestAThirdPartyCallCarryingThisMachinesKeyIsRefusedBeforeAnyoneIsAsked` (exact
values, raw and base64, with a key that has no shape), and
`TestTheNameRuleRedactsNamedSecretsAndNothingElse` (names, and ten arguments it
must leave byte for byte). Each fails with its layer removed.

**Trigger.** A secret reported leaving through a third-party call, or a tool
broken by a redaction: the first says the name list is too narrow, the second
that it is too wide.

