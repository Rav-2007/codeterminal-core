# Keeping an MCP server running between messages — design

**Status: approved by the owner and built, 2026-12-12 (`daemon/mcpkeep.go`); see "As built" at the end.**

## Why

Roadmap C3 checked a browser through an MCP server the user adds (Playwright's).
It works within one request. In the next request, though, the page is gone:
"open the site" in one message and "click login" in the next fails, because the
daemon starts every MCP server at the top of a turn and stops it at the end
(`daemon/mcpruntime.go` `buildRegistryFrom`, `mcp.Registry.Close`).

The owner decided on 2026-12-12 to add an **opt-in keep-alive**. A server the user
marks keeps running between messages until they quit, start a new chat, or remove
it. Every other server still starts fresh on each request. The owner also asked
for this design and a threat-model update before anything is built.

## What the user does

```text
/mcp-server keep browser       # keep it running between messages in this chat
/mcp-server keep browser off   # back to starting fresh each request
/mcp-server                    # the list says "kept running · idle 3 min" or "starts each request"
```

- The terminal and VS Code get the same command. It writes `"keep_running": true`
  into the server's block in the user's servers file. A project's `.mcp.json`
  cannot set it: that file is someone else's text, and keeping a process alive is
  the user's choice.
- Adding a server does not keep it. Keeping is a second, separate step, and the
  list always shows which servers are kept.

## How it behaves

1. **A conversation owns the running copy.** The copy belongs to one client run
   (the `session` it already sends) and one chat (a new `conversation` id, below).
   A turn of the same chat borrows it. Any other chat or client gets a fresh copy,
   as today.
2. **A new conversation id.** The terminal and VS Code send a random
   `conversation` id with every request. They make a new one on a new chat
   (`ctrl+n`, `/clear`, VS Code's new chat) and on `/resume` or `/rewind` into a
   different chat. A request without the id (an older client, headless, a job)
   never keeps anything: the server starts fresh each request, as it does today.
3. **What ends a kept copy.** Each of these stops it and its whole process group:
   - `/mcp-server keep … off`, or `/mcp-server remove`;
   - a change to its block: command, arguments, environment or its keys (a
     fingerprint is compared on every borrow);
   - a turn from a different conversation of the same session;
   - 15 minutes without a turn (`mcp.keep_idle_minutes`, from 1 to 120);
   - the daemon stopping.
   The client and the daemon log say why.
4. **One turn at a time.** A kept copy is lent to one turn. A second turn of the
   same chat that arrives while it is lent, such as a `/team` phase or a VS Code
   window racing the terminal, gets a fresh copy for that turn only.
5. **At most 4 kept copies** across the daemon. A fifth stops the one idle
   longest.
6. **Plan mode, and anything that withholds third-party servers, never borrows.**
   The check that returns before any server starts stays first.
7. **Approvals do not change.** Every call is asked under its policy, as now. A
   yes "for this turn" still ends with the turn, even though the process lives
   on.
8. **A server that died is replaced.** A kept copy found dead at borrow time is
   restarted once, reported as today's "stopped while running" is.

## What changes in the threat model

New rows for `MCP_LANE_B_THREAT_MODEL.md` (K for kept):

| # | A kept server … | Risk | Answer |
|---|---|---|---|
| K1 | carries a page's text into the next request | Text injected in one turn, for example by a hostile page, is still loaded in the next turn. Tool results are not kept in the chat, so today it would be gone. | Only within the same chat. Approvals are unchanged. The result frame (`<lane_b_output>`) and every defence on result text still apply. The list says the server is kept, and `keep off` ends it. |
| K2 | crosses chats or clients | State from one chat, a login for example, is reachable from another. | Keyed by session and conversation; a different one stops the copy first. Clients without a conversation id keep nothing. |
| K3 | lives longer with the user's full rights | An unconfined process is around for minutes, not seconds. | Opt-in per server; at most 4; stopped after 15 idle minutes; process group killed on every end (M4's teardown). On Linux, kept servers also get `Pdeathsig`, so the leader dies with the daemon even when the daemon is killed outright. Elsewhere a crashed daemon leaves it until idle or reboot, as a per-turn server can be left today. |
| K4 | is reached in plan mode | A process started or used in the mode that promised not to act. | Never borrowed there; the early return stays first. |
| K5 | runs with an old configuration | The user changes the command, or a key, and the old one keeps running. | Fingerprint compared on every borrow; any change stops it. |
| K6 | holds memory | An idle browser holds about 200 MB or more. | The idle stop, the cap of 4, and the list showing it. |

## Tests, before it is called done

Each test is written to fail first, and each rule is broken in turn and caught:

- the same process (the test server's pid) answers two turns of one chat when
  kept, and a different one when not kept;
- a new conversation, a different session, `keep off`, `remove`, a changed block
  and the idle stop each end it, with no process left;
- plan mode starts nothing;
- a request without a conversation id keeps nothing;
- a second turn while the copy is lent gets its own copy;
- the cap of 4 stops the copy idle longest;
- killing the daemon with SIGKILL leaves no kept server leader on Linux;
- both clients send the conversation id, and make a new one on a new chat,
  `/resume` and `/rewind`;
- the browser harness: "open" in one message and "read the heading" in the next
  succeed, in a scratch home with a stand-in model.

## Not in this design

- Keeping a server across daemon restarts or between chats.
- Sharing one copy between the terminal and VS Code.
- Starting a kept server before the first turn that would use it.

## As built (2026-12-12)

Built as designed. The code is `daemon/mcpkeep.go` (the keeper, the
`keep`/`keep_off` actions), `daemon/mcp/keptstart_linux.go` (`Pdeathsig`), the
chat id in `clients/tui/conversation.go` and `clients/vscode/src/chatPanel.ts`,
and `/mcp-server keep` in both clients (`clients/tui/mcpserver.go`,
`clients/vscode/src/mcpKeepCommand.ts`). Where it differs from the text above:

- **The list.** A kept server's status line ends in "· kept running · idle 3 min",
  or "· kept between messages (not running now)" before any chat has started it.
  Servers that are not kept show their line as before, without "starts each
  request": that would add the same words to every server for everyone.
- **What a kept copy is compared on.** The fingerprint covers the command, its
  arguments, the folder it starts in, the environment it is given (names and
  values, so a changed key counts), and its message and handshake limits. Only
  a digest is kept.
- **A copy another turn is using** is not stopped under it. A new chat, or a
  changed setting, marks it, and it stops when that turn gives it back; the new
  turn starts a copy of its own.
- **`update`, `disable` and `remove`** stop the kept copy at once, not at the
  next borrow. `update` keeps the server marked as kept.
- **The kernel kill on Linux.** Kept servers are started from one thread that
  never ends, because `prctl(2)` says the parent-death signal follows the thread
  that forked. On the 7.0 kernel this was built on, a thread ending did not send
  it, so that part could not be shown to matter here; the SIGKILL of the whole
  daemon was shown to kill the server (`TestAKeptServerDiesWithAKilledDaemon`).
- **Remote servers** cannot be kept: nothing runs here. `/mcp-server keep` on one
  says so.

Every test listed above is in `daemon/mcpkeep_test.go`,
`daemon/mcp/keptstart_linux_test.go`, `clients/tui/conversation_test.go` and the
VS Code suites `mcpKeep.test.ts` and `sessionAndHunt.test.ts`, except the
browser harness run, which is reported in the pull request.
