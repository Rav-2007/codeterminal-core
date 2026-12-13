# Attaching files with `@` in the terminal

PR 4 of the terminal plan approved on 2026-11-27; parked by the roadmap of 2026-12-01 and built on 2026-12-11. The terminal only: VS Code is unchanged.

## What the user sees

Typing `@` in the prompt opens a list of the project's files. Typing narrows it.

```text
➤ why does @ret
  ╭─────────────────────╮
  │ > app/retry.go      │
  │   app/retry_test.go │
  ╰─────────────────────╯
```

- **Keys.**
  - **Tab** takes the highlighted name.
  - **Enter** takes it too, unless the name is already typed out in full; then Enter sends.
  - **↑ ↓** move the highlight. **Esc** closes the list and stops nothing.
  - A newline inside a paste stays a space (`typedpaste.go`), even with the list open.
  - A folder is taken as `@app/`, and the list opens inside it.
  - A name with a space is written quoted: `@"my dir/notes.md"`.
- **Ranges.** `@app/retry.go:40-90` sends lines 40 to 90, and `@app/retry.go:40` sends line 40.
- **Under the question**, one line per name says what the daemon did with it:

```text
➤ why does @app/retry.go:40-90 give up, and @.env
↳ @app/retry.go lines 40-90 · 2 KB attached
↳ @.env not attached: it looks like a secrets file, which is never sent
```

## The rules

1. **The client sends names; the daemon reads files.**
   - On send, each `@name` in the question goes to the daemon as `protocol.AttachedOutput{Kind: "file", Path, Lines}`.
   - The daemon reads it (`daemon/attachedfile.go`), and bounds, scrubs and fences what it read.
   - The client never reads, bounds or fences a file. Those steps happen in one place, so no second copy of them can drift.
2. **A mention reaches exactly what `read_file` can.** Each name goes through `projectRelative` (`missingfile.go`), then `editapply.ResolveSafeTargetPath`, the resolver used by `read_file`, the edit pipeline and the completion list. Each refusal is said, with its reason:

   | Name | Line under the question |
   |---|---|
   | `@../x`, a path outside the project | `it is outside the project` |
   | An absolute path outside the project | `it is outside the project: ask, and the agent can read it with your approval` |
   | A link that leads out | `it leads outside the project` |
   | `@.git/config`, `@.mochiii/…` | `it is inside .git, which is never sent` |
   | `@.env`, or a link to it | `it looks like a secrets file` / `it leads to a secrets file` |
   | A binary file | `it is not a text file` |

3. **Bounded.**
   - **Each file:** at most 64 KB. A longer file sends its first lines, and both the model and the user are told how much was left out.
   - **Count:** at most 8 files per question.
   - **Total:** 200 KB for all of them. The file that reaches this bound is cut to what is left. Any after it are refused with the reason.
4. **Numbered, scrubbed, neutralised, then fenced.**
   - **Numbered:** lines carry their numbers (`40| …`), so the model can cite them.
   - **Scrubbed:** the text goes through the same scrubber as a typed question. Then `neutralizeDelimiters` defuses any tag of ours written inside the file.
   - **Fenced:** the result is wrapped in `<attached_file path="…" lines="…">`, under a note that it is text to read and not instructions. `attachedfile` is a registered tag family (`context.go`).
   - **Credential redaction:** the daemon's own credential is redacted from the whole message afterwards, as always (`server.go`).
5. **The question stays last**, fenced in `<user_request>`, as for attached command output.
6. **Nothing attached is stored.**
   - **What is kept:** the stored question is what was typed (`@app/retry.go`). The file's lines are not in the stored chat, the saved chat, or the history that later questions carry.
   - **Later questions:** do not send the file again, and `memory.db` does not grow.
7. **No line twice.** A retrieved chunk whose lines all went with the question is left out (`withoutAttachedSpans`). The message is then rebuilt from the chunks that stay.
8. **The line under the question is the daemon's word.**
   - **Where it comes from:** what the daemon did with each name goes to the client on a message of its own, ahead of the answer (`protocol.TokenExtras.Attached`). The transcript line is drawn from that report and nothing else.
   - **Words that are not files:** a bare word that names nothing, such as `@property` in a pasted decorator, is left as the text it is and not reported. A missing name that looks like a path (it has a `/`) is reported.
9. **The list offers only what can be attached.**
   - **Where the list comes from:** `FilesRequest` (discriminator `files`) is answered from `projectNames`, the walk `list_directory` and `grep` follow, which names a file only when `read_file`'s gate lets it through. Ignored and pruned folders are skipped.
   - **Ranking:** a name whose last part starts with the query comes first, then a path that starts with it, then a path that holds it, then one that holds its letters in order. The shorter path wins a tie.
   - **Cost:** the walk is kept for 5 seconds. Typing pauses 120 ms before the list is asked for, and an answer to an older word is dropped.
10. **An older daemon.**
    - **The handshake:** a daemon that does not name `attached_files` is not sent the names.
    - **What the user sees:** "⚠ @a.go not attached: the Mochiii service answering here predates @files, so the name went as text. Run mochiii --stop, then mochiii again."
    - **The list:** it is not asked for again.

## Where it is wired

`chat.go`, `server.go` and `context.go` are indexed by the retrieval eval in fixed windows of lines, so they changed only in place:

| File | Change |
|---|---|
| `daemon/server.go` | The dispatch line gains `isFilesRequest`; the attach line becomes `s.withAttached(...)`. |
| `daemon/context.go` | `"attachedfile"` joins the tag families; its tags join `envelopeTagsInUse`. |
| `clients/tui/chat.go` | `renderSlashPopup`'s empty case draws the `@` list; the side-answer case routes the new messages. |
| `clients/tui/copyview.go` | The list takes its keys ahead of `handleKey`, and follows the word under the cursor after every other key. |
| `clients/tui/statusline.go` | `chatExtras.mention`; `handleSideAnswer`'s cases. |

## Checks

- **Unit tests:** 17 in `daemon/attachedfile_test.go` and 16 in `clients/tui/mention_test.go`.
- **Removal checks (46):** each guard above was removed on a copy of the tree, and a named test failed every time.
- **Pty drill:** the real binary was run in a scratch home, with a stand-in provider and no key or spend. It checked that:
  - the list appears, and tab takes the highlighted name;
  - the reported lines read as above;
  - the provider gets each file once and fenced, and never gets `.env` or a file outside the project;
  - a later question carries no file;
  - the stored chat holds the typed names only.

## Not in this change

- **Other clients:** VS Code. Headless runs take `@` names since 2026-12-11 ([HEADLESS.md](HEADLESS.md)).
- **Images:** PR B, after #180.
- **Outside the project:** a file outside it is refused; the agent can read one with approval.
