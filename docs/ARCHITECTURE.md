# Architecture — how Mochiii is put together

**Written 2026-12-01 at `a93be0b`**, read off the code. This page owns four things: the
processes, the path of one request, where state lives, and the rules that shape the code.
Other facts have other owners:

| For | Read |
|---|---|
| Which file holds which subsystem | [`HANDOFF.md`](HANDOFF.md), Part 2 |
| What each capability does today, and its gaps | [`IMPLEMENTATION_STATUS.md`](IMPLEMENTATION_STATUS.md) |
| What each security control promises | [`../SECURITY_MODEL.md`](../SECURITY_MODEL.md) |
| Every trust boundary the product crosses | [`TRUST_BOUNDARIES.md`](TRUST_BOUNDARIES.md) |
| Commands, flags and settings | [`REFERENCE.md`](REFERENCE.md) |
| What changed in each release | [`RELEASE_NOTES.md`](RELEASE_NOTES.md) |
| What is planned, in what order | [`ROADMAP.md`](ROADMAP.md) |

Citations are a file and a symbol, never a line number ([`README.md`](README.md)'s rule).

---

## 1. Processes

```
terminal app (clients/tui) ──┐                         ┌── embedding helper (local ONNX model)
                             ├── socket, NDJSON ──► daemon ──┼── language servers, MCP servers
VS Code (clients/vscode) ────┘   same user only        │     └── model provider (HTTPS)
                                                        └── state on disk (section 3)
```

- **One binary, several roles.** `mochiii` is the terminal client by default.
  `mochiii daemon` (or the same binary named `mochiii-daemon`) is the daemon.
  `mochiii index`, `mochiii status`, `mochiii mcp` and the rest are daemon subcommands.
  `__embedder-helper` is the helper, and only the daemon starts it. The role is decided
  in `daemon/programrole.go`.
- **One daemon per user per project.** Its socket and lock file are named after a hash of
  the project's real path, in a per-user runtime directory with mode 0700. A second
  daemon for the same project exits with code 3. The terminal starts the daemon detached,
  so it outlives the chat; `mochiii --stop` ends it. VS Code adopts a running daemon or
  starts one. The daemon opens no network port.
- **The embedding helper** is a separate process running the local BGE-small model over
  its own same-user socket. The daemon supervises and restarts it
  (`daemon/helperproc.go`, `helper/`).
- **Language servers and MCP servers** are child processes started on demand
  (`daemon/lsp_bridge.go`, `daemon/mcp/stdioclient.go`). Remote MCP servers are reached
  over HTTP.
- **The model** is whatever the user connected: a provider `/connect` lists, or a local
  server on 127.0.0.1. `proxy/` is the managed tier's hosted relay in front of
  OpenRouter. It is a separate deployment, not part of the local install.

## 2. One request, end to end

1. **Accept.** `Serve` accepts the connection, and `handleConn` checks that the peer is
   the same user (`protocol.AuthorizePeer`) before reading a byte (`daemon/server.go`).
2. **Handshake and dispatch.** `serveConn` reads the handshake (protocol version, client
   name, capabilities, window), then exactly one request. Which key the request carries
   decides its type: apply an edit, undo, status, connect / MCP / rules / GitHub / local
   models, search, history, and otherwise a prompt.
3. **A prompt**, in this order:
   - task and budget actions are answered first (`serveTaskAction`, `serveBudgetAction`);
   - the spend gate runs before any model call (`spend.reached`, `daemon/spend.go`);
   - the history is prepared, or summarised if it would otherwise be cut
     (`foldOrPrepare`, `daemon/fold.go`);
   - in a turn without tools, the code index is searched and the hits are folded into the
     prompt (`daemon/context.go`); an agent turn resolves only `file:line` references
     written in the prompt, and otherwise searches through its tools;
   - the prompt is scrubbed (`scrub`, `daemon/scrub.go`), and this machine's own keys are
     redacted wherever they appear;
   - a long task is opened or resumed (`openTaskRun`, `daemon/longtask.go`);
   - the system message is built (`planModeSystemPrompt`, `withUserRules`, and the active
     spec's `specAnchor`), and the saved rules are repeated beside the question
     (`withRulesBesideTheQuestion`, `daemon/userrules.go`).
4. **Answer.** A greeting is answered on its own, with a short system message and no
   tools. An agent turn goes to `runAgentTurn` (`daemon/agentturn.go`), which runs a single
   loop, a long task or a `/team` pipeline. Anything else is one streamed completion
   (`streamWithRetry`, `daemon/retry.go`).
5. **Every tool call** goes `dispatchToolCall` → `resolveExecutable` (the decision chain;
   [`IMPLEMENTATION_STATUS.md`](IMPLEMENTATION_STATUS.md) section J) → the registry → the
   tool's handler. The result is capped, scrubbed and neutralised (`renderToolResult`,
   `daemon/toolresult.go`) before the model sees it, and the decision is written to the
   audit log.
6. **Edits are not written during the turn.** They are made in the turn's private working
   copy (`daemon/stage.go`) and offered as one diff at the end. The client applies what the
   person accepts (`handleApplyEdit`, through `editapply`'s gates), and undo restores from
   the backup taken before the write.
7. **Persist.** `persistTurn` stores the scrubbed exchange in `memory.db`.

**Who decides what.** The model proposes. The daemon decides what may run (policy, gates,
limits). The person approves. A client displays and relays, and never wraps or rewrites
text for the model: the daemon is "the one place that neutralises a forged tag, scrubs a
secret and bounds the size" (`protocol/attached.go`).

## 3. Where state lives

| Place | Holds | Written by |
|---|---|---|
| `~/.mochiii/` | `credentials.json` (provider, key, model), `mcp-servers.json`, `mcp-secrets.json`, `github.json`; `models/` (the embedding model); `trash/` for files the agent deleted from the home folder | `daemon/credentials.go`, `daemon/mcpuser.go`, `daemon/mcpsecrets.go`, `daemon/githubcred.go`, `daemon/modelfetch.go`, `daemon/fileops.go` |
| The state directory: `$XDG_STATE_HOME/mochiii`, else `~/.local/state/mochiii` (`%LOCALAPPDATA%\mochiii` on Windows) | `memory.db`; saved chats (`history/`); saved rules (`rules/`); spend per day (`spend/`); long-task ledgers (`tasks/`); daemon logs | `daemon/memory.go`, `daemon/chatarchive.go`, `daemon/userrules.go`, `daemon/spend.go`, `daemon/taskledger.go` |
| `<project>/.mochiii/` (added to `.gitignore` when the project is indexed; the agent can neither read nor write it) | the code index (`index/`), edit backups (`backups/`), the trash (`trash/`), the tool-call audit (`logs/toolcalls.jsonl`) | `daemon/index_cmd.go`, `daemon/server.go`, `daemon/fileops.go`, `daemon/toolaudit.go` |
| The runtime directory: `$XDG_RUNTIME_DIR/mochiii`, mode 0700 | one socket and one lock file per project | `protocol/` |
| The user cache directory | the working copy of a turn or a long task, removed when it ends (leftovers are swept when the daemon starts) | `daemon/stage.go` |

Nothing a project's repository contains can change how Mochiii behaves: saved rules and
the per-project state live outside the repository on purpose (`daemon/userrules.go`).

## 4. Rules that shape the code

- **Three files must not grow:** `daemon/server.go`, `protocol/protocol.go` and
  `clients/tui/chat.go`. The retrieval eval indexes this repository in fixed 40-line
  windows, so a line added high in a file moves every window below it and can cost the
  eval a question. New server state goes in `serverExtras` (`daemon/serverextras.go`);
  new wire fields go in an extras struct embedded in place of an existing line
  (`protocol/extras.go`). Both files say what was measured.
- **New wire behaviour is a feature string** in the handshake (for example
  `protocol.FeatureRules`). Fields are only ever added, so an old client and a new daemon
  still work together.
- **Text from a repository or a request can narrow a turn, never widen it.** A `/team`
  phase is a restriction on the tools a turn may use ("IT CANNOT WIDEN WHAT A TURN MAY
  DO", `PromptRequest.Pipeline` in `protocol/protocol.go`). Every new kind of
  repository-supplied text follows the same rule.
- **The daemon owns every fence, scrub and bound** (section 2). A new tag the model will
  see is registered in `protectedTagFamilies` (`daemon/context.go`) so that a forged copy
  is neutralised.
- **Every guard has a test that fails when the guard is removed**
  ([`ENGINEERING_METHOD.md`](ENGINEERING_METHOD.md)), and every gate is described in
  [`TESTING.md`](TESTING.md).

## 5. What the roadmap adds

[`ROADMAP.md`](ROADMAP.md) adds four layers around the request path above without
replacing any part of it:

1. **An autonomy level on every turn**, set by the connection and never by text. The
   decision chain in step 5 stays the only decision point; the level is one more input.
2. **Instructions and skills**: project instructions, user commands, then SKILL.md
   skills. All of them are text that can narrow a turn and never widen it; the one
   thing a skill adds is its own scripts, run sandboxed, without network, each run
   asked (`run_skill_script`).
3. **Experience**: the long-task ledgers, searchable by the agent, as the record of what
   worked, with skills proposed from tasks that passed the finish gate.
4. **A scheduler**: jobs the user defines, run as headless turns under the same decision
   chain.
