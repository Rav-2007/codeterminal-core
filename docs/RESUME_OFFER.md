# Offering to resume a long task that was cut off

Roadmap P2, "Resume offered". Approved by the owner on 2026-12-10, and built the same day.

## The problem

A long task (`/task`, `/fix`, `/debug`, `/refactor`, `/hunt`) saves its ledger and the working copy's diff after every segment, so a task that is cut off can always be carried on with `/task resume`. What was missing was anyone saying so. A terminal opened the next morning showed an empty screen, and the work stayed saved only for someone who remembered it was there.

A task is cut off in one of two ways, and before this change neither left the user a reminder:

| Way | What causes it | What the ledger says afterwards |
|---|---|---|
| **Interrupted, hard** | The daemon dies mid-run: a crash, `kill -9`, power lost. Nothing is left to save a final state. | `running`, for good |
| **Interrupted, clean** | The daemon shuts down mid-run: SIGTERM, `mochiii --stop`, a logout. Every connection's context comes from the shutdown signal (`server.go`), so the run saves itself. | `stopped`, and, before this change, the detail "you stopped the task", which no one had done |
| **Stopped** | The task's client goes away: a closed terminal, a dropped connection, or esc. All three are one closed connection to the daemon. | `stopped`, "you stopped the task" |

The restart drill found the clean case. The plan had assumed a shutdown also left `running`; the drill showed the run saves itself, under the wrong detail. A run cut by shutdown is now saved with the detail `taskInterruptedStop`, so the line, the review and the resumed run all say it was interrupted.

Interruption also caused a smaller bug: `/task review` reported a hard-interrupted task as "is running", and a terminal shown that status would draw a task in progress.

## What the user sees

At launch, in place of an empty screen, one line:

> ↻ Your /fix task "make the login test pass" was interrupted 2h ago when Mochiii stopped · 4 segments · $0.12 · 3 files changed
> /task resume carries on · /task review shows its changes · /task discard drops it

For a stopped task, the first line reads "stopped 20m ago before it finished" instead.

## The rules

1. **Which task.** Only the project's latest task, and only when it is `stopped`, or interrupted.
   - **Interrupted** means it was saved as a shutdown cut it, or its ledger says `running` while no request in this daemon runs it.
   - **Not offered:** a task that ended on its own verdict (finished, blocked, out of budget, stuck, failed). Its user saw how it ended.
2. **A line, not a question.** Launching never blocks and never takes the user's keystrokes. It calls no model, so it costs nothing.
3. **Once per interruption.** The daemon writes an `offered` file beside the ledger, holding the ledger's `Updated` time. A later run of the same task that is cut off again is offered again.
4. **Seven days at most.** A task cut off longer ago than that is taken as abandoned. `/task resume` still carries it on.
5. **The terminal only, and only at launch.**
   - **How it asks:** the terminal declares `protocol.CapTaskOffer` on the one connection it opens at launch, and on no other.
   - **Who gets nothing:** headless runs and VS Code don't declare it.

## Why "interrupted" can be trusted

A clean shutdown is recorded by the run itself: it checks the daemon's shutdown signal when it stops.

For a hard stop the test is: the ledger says `running`, but the ID is not in `Server.runningTasks`. That is sound because a project has exactly one daemon:
- **One socket per project.** The socket is named by `protocol.WorkspaceTag`.
- **Never two at once.** The startup lock (#176) keeps a second daemon from starting beside it.
- **One map.** That one daemon holds every task it runs in `runningTasks`.

Nothing is written to decide it: the ledger is read, never rewritten.

## Where it lives

| Part | File |
|---|---|
| The capability and the `TaskOffer` struct, on the handshake's `HandshakeExtras` | `protocol/taskoffer.go`, `protocol/extras.go` |
| The rules, the `offered` record, `taskInterrupted`, and the handshake hook | `daemon/taskoffer.go` |
| A run cut by shutdown saved as interrupted; `PriorStop` for a resumed interrupted task; `/task review`'s wording and status | `daemon/longtask.go` |
| The line: goal sanitised and kept to one line, age worded as the saved-chat list does | `clients/tui/taskoffer.go` |

**Files kept at their line count:** `server.go`, `protocol.go` and the terminal's `main.go`. The retrieval eval indexes files in fixed windows of lines, so new code went into new files and these were edited in place.

## Tests

**Daemon (`daemon/taskoffer_test.go`).** One test per rule:
- an interrupted task is offered once per interruption;
- a run cut by shutdown is saved and offered as interrupted, while one cut by its client still says the user stopped it;
- a stopped task is offered;
- the five self-ended states are not;
- a task running now is not;
- seven days is the limit;
- only a client that asks is offered, over the socket;
- only the latest task;
- an unreadable ledger is skipped and the handshake still succeeds;
- resuming keeps how the task ended;
- a review says "was interrupted" and sends `stopped`.

**Terminal (`clients/tui/taskoffer_test.go`):**
- the wording;
- control characters and long goals;
- no offer, no line;
- a source guard that only the launch connection declares the capability.

**Protocol (`protocol/taskoffer_test.go`):** the offer is one top-level key, absent when there is none.

## Not built

- **A task that finished, but whose review the terminal never showed**, because it closed during the review.
  - **Why not:** the same line could cover it, but tasks saved before the review record (#168) have no `review.json`, so it would misfire on them.
  - **What would settle it:** measuring how often it happens first.
- **Resuming on its own; VS Code.**
- **Saving an interrupted ordinary turn; keeping checkpoints on disk.**
