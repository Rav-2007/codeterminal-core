# Rewind

The terminal plan's PR 6 (approved by the owner on 2026-11-27, re-planned on 2026-12-11). This doc covers going back to before an earlier question: the conversation, the files the answers changed, or both. It applies to the terminal only; the VS Code extension does not have it yet (see "Not in this").

## What you see

esc twice with nothing running and nothing typed, or `/rewind`:

```text
Rewind to before which question?
> "add retry to the client" · 3 min ago · 2 files
  "why does retry give up" · 9 min ago
enter choose · esc cancel · changes made outside review are not put back
```

enter on a question offers what goes back:

- **c** (or enter again): the conversation and the files;
- **o**: the conversation only;
- **f**: the files only;
- esc goes back to the list.

```text
⟲ rewound to before "add retry to the client": 4 messages removed, 2 files put back, 1 left as it is (app/retry.go: changed since)
➤ add retry to the client▌
```

The chosen question is put back in the prompt, to send again, change or clear.

`/undo` is the files of the last question, at once, with the conversation kept:

```text
↶ undone: the last answer's changes: 2 files put back
```

## What goes back

| Change | Goes back by | Left as it is when |
|---|---|---|
| An edit applied in review | `runUndoSession`, the code `edits undo` and the daemon's undo request use: the file as it was before, or removed if the edit made it | the file changed since the edit (it is named: "changed since") |
| A file or folder the agent deleted (`delete_path`) | the trash it was moved to, through `restoreFromTrash` | something is at its path again |
| A move the agent made (`move_path`) | moved back | either end changed since: the destination is gone or differs in size or time, or the source path exists again |
| The conversation | the stored rows from that question on are deleted | never; if putting a file back **failed** (an error, not "changed since"), the conversation is left as it was so the rest can still be put back |

Changes go back newest first, all of them under the project's apply lock, so two questions that edited one file end with the first version.

Not put back: anything made outside Mochiii's review. That covers a command's own writes, git, an installer, and your own editing. The list says so on its last line.

## How it works

**The daemon cuts the chat; the client knows the edits.** Rewind is a history action (`HistoryRewind`, [`protocol/rewind.go`](../protocol/rewind.go)):

1. **List.** The client asks for the stored questions. It gets them newest first, with when each was stored and the chat's revision. A fold's or `/compact`'s summary is not a question and is never listed.
2. **Rewind.** The client sends:
   - **Drop**: how many of the newest questions go, the chosen one included;
   - **Question**: its text;
   - **Revision**: the revision it got with the list;
   - **Chat and Files**: the mode;
   - **Sessions**: the backup sessions of this window's reviews for those questions, newest first.

**The point is named by its place from the end, not by a row id.** A fold or `/compact` writes the chat again with new ids, but only at its front, so "the second question from the end" names the same question afterwards. The daemon checks two things under the chat's lock:
- the revision is still the chat's;
- the question at that place still has that text.

If either fails, nothing is done: "the chat changed since the list was made; open /rewind again". The client then catches up.

**Which edits belong to which question** is only known on the client. The client applies a review's edits itself ([`editapply.Apply`](../editapply/apply.go)) into a backup session it made. So when a review ends, the client records the session on the question the review answered (`turn.mark`) and pins it:
- **The pin:** `PinBackupSession` writes `pin-<window id>` into the session folder.
- **What it changes about pruning:** pruning normally keeps the 5 newest sessions. It skips a session with a pin younger than 24 hours.
- **When pins come off:** the window removes its pins when its chat is cleared (`/clear`, ctrl+n) and when it quits. A pin left by a window that crashed expires.

The daemon accepts only sessions inside the project's own `.mochiii/backups` (`isWorkspaceBackupSessionDir`). Anything else is listed as gone and nothing in it is read.

**Which deletes and moves belong to this chat** is recorded by the daemon:
- **Deletes:** a trash entry now names the chat (surface and window) whose agent deleted it.
- **Moves:** a move writes a small record to `<root>/.mochiii/moves/<id>.json`, with the moved file's size and time. Records are kept as long as the trash keeps a delete (30 days).
- **Selection:** rewind takes this chat's entries made after the exchange before the chosen question was stored. Another window's are never touched.

**The client's transcript.** After a rewind of the conversation, the client cuts its transcript back to the chosen question, so lines that were only on screen before it stay. This needs the question's place in the transcript, which the client finds by matching the stored questions from the end. If it is not there (a chat resumed from `/history`), the client takes the daemon's chat whole. In that case it sends no sessions: questions from before this window opened rewind the conversation only.

## Limits

- Not during a turn, a review, or with a panel or a question waiting.
- Past the summary a fold or `/compact` wrote only while the messages it replaced are kept (see the end of this page). A chat resumed from history, or one whose kept file is gone or does not match, stops at the summary.
- Questions from before this window opened (a resumed chat) rewind the conversation only: another window's reviews made their backups.
- Changes made outside review are not undone.

## Tests and checks

- **`daemon/rewind_test.go` (14 tests)** covers:
  - the list, newest first, with no summary;
  - the cut, exactly `Drop` questions, with the revision moving and another window's chat untouched;
  - refusals: a stale revision, a wrong question, no mode, out of range;
  - the summary is never cut;
  - two sessions on one file go back newest first;
  - a file changed since is left and named;
  - a file the edit made is removed;
  - sessions from outside the project's backups are refused;
  - this chat's deletes come back, not an older one's or another window's;
  - a move goes back only while unchanged, and a forged move record is judged again;
  - a failed file step leaves the chat;
  - the conversation-only mode;
  - the feature is offered.
- **`editapply/backup_test.go`:** a pinned session survives pruning; an old pin, a removed pin and a path-shaped pin name do not hold one.
- **`clients/tui/rewind_test.go` (11 tests)** covers:
  - esc esc (apart, over typed text, mid-turn: no);
  - the list's rows and what the choice sends;
  - the three modes;
  - a question not on screen;
  - refusals (moved, stopped, an older daemon);
  - `/undo`;
  - not during a turn;
  - esc and keys while open;
  - the review's mark and pin, unpinned on quitting and clearing;
  - inline mode printing only the note;
  - the anchor.
- **Removal checks (47):** every guard named above, taken out on a copy of the tree, makes a test fail.
- **Drill:** a pty run with a scratch home and a stand-in provider (no network, no spend):
  - two questions apply edits and a third deletes a file;
  - rewinding to before the first puts both edits and the file back, cuts the stored chat, and returns the question to the prompt;
  - a file hand-edited in between is named and left.

## Not in this

- The VS Code extension. Its review applies edits through the daemon, so its sessions would have to be recorded the same way first.
- Rewinding past a fold (added 2026-12-11, below).
- Undoing changes made outside review.

## Past a fold (2026-12-11)

A fold or `/compact` writes the chat again as a summary and its newest messages. The messages the summary replaced used to be gone from the chat store, so rewind stopped at the summary. They are now kept, so `/rewind` lists every question and can go back before any of them.

- **Where they are kept.** The rows go, word for word with their times, into one file per chat: `<state>/folded/<hash>.jsonl.gz`. The hash is of the chat's whole scope (project, surface and terminal window), so one window never reads another's. The file is 0600 in a 0700 folder (`daemon/foldkeep.go`). A second fold appends to it.
- **Trusted only while it joins the chat.** The file's first line names the message the chat kept right after the fold (its role, time and a hash of its text). The file is read only while the chat begins with a summary followed by exactly that message. Anything else means the chat was replaced another way, for example resumed, pruned or cleared by an older daemon. The file is then ignored with a log line, and rewind stops at the summary as before. A fold that does not join a stale file starts a new one instead.
- **Going back before a folded question.** The chat becomes the kept messages before it, word for word, and the summary goes. Choosing the first question after the summary gives every kept message. The file is then removed, since nothing is folded any more. The files go back as for any rewind, from the time of the exchange before the chosen question. A question in the chat as it is rewinds as it always has, and the file stays.
- **Bounds.**
  - At most 1,000 messages and 8 MB compressed. The oldest are dropped first, whole questions at a time.
  - The file is read through a 64 MB bound once unpacked, so a file that grew or was planted larger cannot fill memory.
  - It is removed with the chat: ctrl+n, `/clear`, resuming another chat, or rewinding into it.
  - It is swept after 30 days without a write or a read.
- **The terminal** needs no change. It shows every message, so its rewind marks (the reviews' backup sessions) are still on the folded questions.
- **Tests (`daemon/foldkeep_test.go`)**:
  - going back past a fold, word for word;
  - the first question after the summary;
  - a rewind after the fold keeps the file;
  - a second fold appends;
  - `/compact` keeps its messages too;
  - clearing and resuming remove the file;
  - another window and another chat never read it;
  - corrupt files are ignored, each by its own check;
  - the bounds;
  - the files put back are only those changed since the exchange before the chosen question.

