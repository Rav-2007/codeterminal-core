# Changelog

All notable changes to the Mochiii extension. The extension has its own version
number; each release also says which Mochiii release it bundles.

## [1.0.3] - 2026-12-14

It bundles Mochiii 1.6.3. Nothing in the extension itself changed: 1.6.3's one
change is to the terminal app's prompt.

## [1.0.2] - 2026-12-13

It bundles Mochiii 1.6.2.

### Before you update

- **Using the terminal app too?** Update it to 1.6.2 first, then reload VS Code.

### Changed

- **Auto asks before commands.** Auto and the terminal's auto-approve follow one
  rule, decided by Mochiii's background service. Auto answers the project's own
  reading, searching and editing by itself. It asks before any command, before
  reading or editing a file outside the project, and before changing the
  project's `MOCHIII.md`.
- **The terminal's commands:**
  - `/github`, `/issue`, `/issues`, `/pr`;
  - `/remember`, `/rules`, `/forget`;
  - `/usage`, `/budget`, `/hunt`;
  - `/instructions` (a project's own `MOCHIII.md`, used after your yes);
  - `/commands` (your own slash commands from `.md` files);
  - `/skills`;
  - `/connect backup`.
- **Web search and fetch** ask first in Manual.
- **Answers are set in a book face,** EB Garamond, bundled with the extension.
- Everything new in Mochiii 1.6.2 that runs in the background service, such as
  pictures, `/rewind` and summarised long chats.

### Fixed

- The Explorer's list of secret files matches the background service's again.

## [1.0.1] - 2026-11-22

The first Marketplace update since 0.1.0 (Linux) and 0.1.1 (Windows). It
bundles Mochiii 1.6.1.

### Before you update

- **Using the terminal app too?** Update it to 1.6.1 or later first, run
  `mochiii -stop` in each folder you use it in, then reload VS Code. The first
  new version to open chat memory upgrades it, and an older version cannot use
  the upgraded file.
- **Installed a `.vsix` numbered 1.1.0 to 1.6.1 by hand?** Uninstall it first.
  VS Code will not replace it with a lower number.

### Changed

- **A quieter panel:** one row under the prompt, three buttons in the header,
  your recent chats in an empty chat, and colours from your VS Code theme.
- **Clearer cards:** an approval has one primary button and a one-line warning;
  an edit shows its change in the card.
- **One place per control:** Settings is one page, Account is one card, and MCP
  servers are one list with one Add server button.
- **Agent mode is on** for providers' models that support tools; web search is
  off.
- **Auto is full access inside the project:** no questions for edits, commands,
  tests, project installs or local git, after a one-time warning. It still asks
  when it recognises going outside the project (computer-wide installs and
  settings included), sending out, or wiping data. The check can miss some:
  commands are not sandboxed. Manual and Plan ask as before. Auto as your
  default can only be set in your own user settings, never by a project.
- **Long tasks continue by themselves** in Auto and Plan, up to an hour or 400
  steps, then offer Resume. A line shows time, steps and tokens while a task
  works, and the totals when it ends.
- **It sees the open folder:** every question carries the project's name and
  top two levels (never secret files). Right-click a file or folder in Explorer
  and choose Add to Mochiii.
- **Code search without the terminal app:** Mochiii asks once per folder to
  index it, or run Mochiii: Index Folder for Code Search.
- **The panel has its own chat**, apart from the terminal app's.
- **MCP servers** can be added from the built-in Marketplace or by command, URL
  or pasted JSON.

### Fixed

- An MCP server's buttons no longer run off a narrow side bar.

# Earlier builds

Only 0.1.0 and 0.1.1 below were published on the Marketplace. The others,
including an older build that was also numbered 1.0.1, were installed by hand.

## [1.6.1] - 2026-11-21

### Changed

- **Web search and fetch no longer ask** when the tools are on `allow`, whatever
  the turn has read, and the red warning lines are gone from the approval cards.
  Set either tool to `ask` to see every call. Secret-shaped values are still
  stripped or refused before they leave.
- **An approval waits for your answer** instead of giving up after five minutes;
  closing the panel still ends it at once.

## [1.6.0] - 2026-11-20

### Changed

- **The panel has its own chat.** The terminal app and the VS Code panel, open on
  the same folder, no longer share one: each has its own chat, saved chats and
  "new chat". The code index, saved rules and spending limits are still shared.
- **Update the terminal app and this extension together.** The first new version
  to open chat memory upgrades it in place, and an older version cannot use the
  upgraded file. Update both, run `mochiii -stop` in each folder you use the
  terminal app in, and reload VS Code.
- **One Enter runs a slash command**, and **Forget key asks first.**
- **MCP:** a server's keys are asked for when it is added; a server that fails to
  start says why; a key written inline in a server's arguments is refused; a
  secret the model writes into a third-party tool's arguments is redacted before
  you are asked and before it is sent, and a call carrying one of Mochiii's own
  keys is refused; one failed call no longer takes a server down. Marketplace cards show a server's whole tool count and say "Needs uv" or
  "Needs Docker". `/mcp-server add` opens the add form.
- **New installs can build their code index again**, from this project's copies
  of the ONNX Runtime archives when Microsoft's address fails.
- Built with Go 1.26.11 (GO-2026-6859).

### Fixed

- A key typed into the connect popup or the `/mcp` key form could end up in the
  chat box, one Enter away from being sent.
- `/diff` failed with "external diff died" whenever there were changes.
- An unknown `/command` was sent to the model, and a local command's answer was
  sent with the next question and taken for the model's reply by `/copy` and
  `/export`.
- The Account page showed a raw error while the background service was down.

### Licence

- **The licence is proprietary, all rights reserved.** Versions already published
  (extension 0.1.1 and earlier) were released under Apache-2.0, and that licence
  still applies to those copies.
- The Marketplace description, README and keywords no longer describe Mochiii
  as local-first or private. What reaches a model provider depends on the model
  you pick.

## [1.5.1] - 2026-10-27

No change to the extension. The release fixes the macOS and Linux installer,
which ends on the line the terminal it ran in needs, and no longer stops part-way
on a startup file it cannot change.

## [1.5.0] - 2026-10-27

### Changed

- **The agent's commands see its own edits.** A command it runs inside your
  project now runs in the same private copy as its edits, reads and checks, so a
  test run tests the change. What a command changes there comes to your review
  with the edits, named as the command's; a file it creates is not offered. The
  approval question says where the call runs: in this turn's working copy, or,
  for `git` and package installers, in your real project. A `git` command that
  writes waits until you have reviewed the changes.
- **A changed test is shown.** When the agent changes the existing lines of a
  test, a pass after that is no longer a "✓", and the check line says which
  tests changed. A check of an earlier version of the changes is no longer a
  "✓" either. Files a command changed in your real project, outside review, are
  named.
- **"Where this stands" under an unfinished answer.** When a turn stops before
  it finishes, or its answer says the tests pass and Mochiii's record says
  otherwise, a short record is added under the answer: why it stopped, what
  changed, and the last check on the final version.
- **A provider failure after the agent has worked keeps its edits,** and a rate
  limit or a silent provider is waited out inside the turn, each wait shown as a
  step of its work.
- **MCP catalog:** a server whose optional settings are unset no longer shows
  "Needs a key", and an entry Mochiii would refuse to add is not offered.
- **Windows:** stopping or replacing the background service can no longer hang.
- **The licence is Apache-2.0.**

### Fixed

- **A request too large to send** no longer reports a count of what could not be
  left out when nothing could be.

## [1.4.0] - 2026-10-24

### Changed

- **An agent task has 24 steps,** not 8: a real task ran out of steps before
  it could check its own work.
- **A request refused as too large is made smaller and sent once more.** When
  that cannot work, the answer says the provider's numbers and what would
  change them (a model with a higher limit, or a key on a plan that allows
  more), instead of suggesting `/compact`.
- **A model on your computer that cannot use tools is answered without them.**
  With `mochiii.apiBase` set to a server on this machine and agent mode on, a
  model with no tool support (on Ollama: codellama, deepseek-coder and others)
  failed every question with "calling model API failed", because the server
  refuses any request that offers tools. The question is now asked again without
  them, you are told once, and later questions to that model skip the tools.
- **A tool call that a local model writes as text runs as that call.** Some
  models, such as qwen2.5-coder, write the call as JSON in their answer instead
  of in the server's tool-call format. It now runs, with the same approvals as
  any other call, and is not shown as part of the answer.
- **Two unusable tool calls in a row end a local model's tools for that
  question.** A call to a tool that does not exist, or with arguments the tool
  cannot read, used to cost a full round trip each until the step limit. After
  two in a row, the model is asked to answer from what it has already read.
- **Thinking that a local model writes as `<think>…</think>` is shown as
  thinking,** not as the start of the answer.
- **The terminal app: `/agent on` checks what a model on your computer can do,**
  and uses it as the full agent, a compact agent with five tools and short
  instructions, or as chat. vLLM no longer refuses questions because of the size
  of the answer requested.

## [1.3.1] - 2026-10-24

### Fixed

- **A question that was never sent no longer shows as being answered.** With no
  key connected, the panel held the question back and showed "Mochiii is
  answering", and a refused key left it that way for good. It now says at once
  that the question was not sent and why, offers **Connect a key**, and sends the
  question once a key works.
- **A turn that hears nothing ends.** After 10 minutes with no word from the
  background service (35 while a tool is running, not counting time spent waiting
  for your approval), the panel says no answer arrived and how long it waited, and
  offers **Try again**.
- **A chat no longer grows with every copy of the open file.** Once a chat was
  reopened or compacted, the copy of your open file sent with each earlier question
  was sent again with every new one, so a few questions could make the chat too
  large. Only the current copy is sent now.
- **The terminal app: a model on your computer is still the one asked after a
  restart.** In 1.3.0, once the background service restarted, it forgot the models
  of the local server it was connected to and asked it for a cloud model instead,
  so every question failed until `/connect local` was run again.
- **The terminal app: a failed question to a model on your computer says what to
  check.** A stopped server now gets "start it again (for Ollama: ollama serve)",
  and a model deleted from the server gets "/connect local lists the ones it has
  now", where both used to get only the cloud provider's wording.

### Changed

- **`mochiii.sendEditorContext` sends at most 6 KB of the open file:** the whole
  file when it is 6 KB or less, otherwise the lines around your cursor or
  selection. It used to send the first 24 KB.

## [1.3.0] - 2026-10-23

The extension is unchanged in this release; what is new is in the terminal app.

### Added

- **Models on your computer, from the terminal app.** `/provider` lists **On this
  computer**, and `/connect local` finds a running Ollama, LM Studio, llama.cpp or
  vLLM server, lists its models and connects with no key.
- **A local model gets your code and no tools** until `/agent on`, and no internet
  tools until `/web on`. Small local models answered well about the code they were
  given and could not run agent mode in our tests.
- **The code sent to a local model fits its context window.** Ollama gives a
  model 4,096 tokens by default and drops the rest without saying so; Mochiii now
  reads the window, sends what fits, and says how to raise it.

## [1.2.2] - 2026-10-23

### Fixed

- **Starting Mochiii outside a project no longer times out.** In a folder with no
  index, such as your home folder, the background service no longer walks every
  folder under it before it answers. On Windows that walk could take longer than
  the 30 s the terminal app waits, which ended in "did not answer within 30s". In
  an indexed project the walk now runs in the background, so the service answers
  at once.

### Added

- **A note when the terminal app starts in your home folder** or at the top of a
  drive: it works on the folder it starts in, so it says to start it inside a
  project instead.
- **`npm install -g mochiii`** works on every system with Node.js 18 or later.
  The packages are on npm from 1.2.1.

## [1.2.1] - 2026-10-22

The first published 1.2 release. 1.2.0 was built but not published, so its
changes, listed under it, reach you here, except npm: the packages are not on
npm yet, so `npm install -g mochiii` does not work.

### Changed

- **The install commands install the terminal app only.** They no longer install
  this extension when they find VS Code; install it from the Marketplace. 1.1's
  `--no-vscode` (`MOCHIII_NO_VSCODE`) is still accepted and does nothing.

## [1.2.0] - 2026-10-21

Built but not published: these changes reached users in 1.2.1, without npm.

Mochiii is one program, `mochiii`, and `npm install -g mochiii` installs it on
macOS, Linux and Windows. Answers start sooner, and code search needs no cgo and
an older glibc.

### Added

- **`npm install -g mochiii`**, the same command in every shell on every OS (Node.js
  18+). npm installs only the build for your computer, and on macOS and Linux the
  `mochiii` command is the native binary itself. The curl and PowerShell lines stay
  for machines without Node.js.
- **Alpine and other musl Linux systems** get a static build without code search,
  from both install commands. 1.2.0's regular Linux build needs glibc's loader.
- **An upgrade restarts the old background service.** After
  `npm install -g mochiii@latest`, the next `mochiii` in a folder restarts that
  folder's service if it is an older version of the same install. A service from
  another install, VS Code's own among them, is left running and named.

### Changed

- **Answers start sooner.** The background service opens its connection to your
  provider while you type, or as it starts, instead of when the question is sent.
  Against a stand-in provider whose connections cost 0.3 s, as a real provider's
  TLS handshake does (0.2-0.4 s measured, more on a cold DNS lookup), a question
  typed after opening Mochiii arrived 0.3 s sooner, and a cold start in an indexed
  project took 0.38 s instead of 0.79 s. Every Mochiii process starts 7 ms sooner.
- **Go 1.26.10**, which fixes GO-2026-6809 in the certificate checks behind every
  provider connection.
- **One binary.** `mochiii` is now the terminal app, the background service
  (`mochiii daemon`) and the code-search helper in one file, with its default
  configuration built in. An install is that file: the archives drop from 22 MB
  to under 15 MB, and the service's commands run as `mochiii index`,
  `mochiii download-model`, `mochiii connect`. This extension ships the same
  binary as `mochiii-daemon`, and it starts its own helper, so there is no
  second file to go missing. Upgrading from 1.1.0 stops its background service
  and replaces its three programs.
- **Code search no longer needs cgo, or a new glibc.** The embedder helper calls
  ONNX Runtime's C API directly instead of through the cgo binding
  `onnxruntime_go`, so every program builds with `CGO_ENABLED=0`. On Linux, code
  search now needs glibc 2.27 (Ubuntu 18.04+, Debian 10+, RHEL 8+), down from
  2.34. Vectors are unchanged: the helper reproduces the old binding's output
  bit for bit.
- Building from source no longer needs a C compiler.

## [1.1.0] - 2026-10-18

One command installs Mochiii on macOS, Linux and Windows, and installs this
extension too when VS Code is present. Code search now works on Windows, and long
tasks judge every check.

### Added

- **One-line install** (`install.sh` / `install.ps1`, attached to every release).
  It covers Linux x64 and ARM64, Apple Silicon Macs, Windows x64 and Windows on
  ARM. It checks the release's checksums, needs no administrator rights, and runs
  `code --install-extension MochiiiAIAgent.mochiii-vscode` when VS Code is
  installed on Linux x64 or Windows x64.
- **The terminal app starts its own background service**, and on the first run
  in a folder offers to download the code-search model and index the folder
  (`--index`, `--no-index`, `--stop`, `--version`).
- **Long tasks judge every check** against the last and the best, and remember
  what failed across segments (#43). This is recorded by default
  (`mcp.correction.mode: shadow`); `on` lets a task act on it.
- Release builds for **macOS on Apple Silicon** and **Linux ARM64** (the terminal
  app), and the code-search runtime for Linux ARM64.

### Fixed

- **Code search was off on every Windows install**, this extension's included:
  the daemon looked for `mochiii-embedder-helper` without its `.exe` and never
  found it.
- A long task counts every model call against its budget; restoring a checkpoint
  never brings back a deleted file; a Python `/fix` can finish on a plain
  `pytest` (#43).

## [1.0.1, earlier build] - 2026-10-16

The first non-preview release. Everything since 0.1.1 (PRs #23–#40), plus the
1.0 fixes below. It is the code tagged v1.0.0, renumbered: that version never
reached the Marketplace, because its upload stalled in verification and was
deleted, and the Marketplace does not let a deleted version number be reused.
A 0.1.1 install updates in place: no setting was renamed or removed, and the
chat's view ids are unchanged.

### Added

- **Mochiii has its own icon in the Activity Bar**, beside Explorer, Search and
  the other agents. Clicking it opens the chat in the primary side bar. The
  secondary side bar home stays, so the chat can still sit beside your files.
  It is one conversation shown in one place at a time; the other place says
  where the chat is and offers **Move the chat here**, and never cuts off an
  answer, an approval or an edit review because you clicked it.
- **The chat in the side bar** (0.2.0 overhaul, #23; Stage 8, #29; Stage 9, #30):
  a work block that folds each turn's tool steps, Try again and Continue on a
  failed turn, a working-folder chooser, Customize, Account and Settings pages,
  `@` context and the composer redesign.
- **MCP servers** (#26, #27, #32–#37): an MCP Servers view and a marketplace
  backed by mochiii.in; server keys kept by the daemon; health checks; remote
  servers over streamable HTTP and SSE; browser sign-in (OAuth); and servers a
  project's `.mcp.json` proposes, each run only once you approve it.
- **The agent can delete, move and restore files** (#38), each asked about, with
  a trash; and **run a terminal command** (#39), approved per call.
- **Project rules** that reach every later chat (#28, #31) and **GitHub reading**:
  issues, pull requests and why CI failed (#40).
- `mochiii.developerDiagnostics` (off by default) shows which daemon component
  raised each notice in the chat. **Mochiii: Show Daemon Log** has the full record.

### Changed

- **Connected tools past the menu limit stay usable.** The model is shown at
  most 24 tools at a time, because a wider menu measurably made it choose worse.
  That limit used to cut the list alphabetically, so a question about Supabase
  projects could run without `list_projects`. Now each question keeps the tools
  that match it best, and the model can look up the rest (`find_tools`) when a
  task needs them. Every call still asks before it runs, exactly as before.
- The chat no longer shows "degraded (tool_menu_truncated)" with a list of
  internal tool names on every turn. Notices are written in plain words; the
  internal component name appears only with `mochiii.developerDiagnostics` on.
- No longer marked as a preview on the Marketplace.

## [0.1.1] - 2026-10-11

Adds the **Windows** package. 0.1.0 shipped for Linux only — not by choice: the
Windows build was produced and was fine, but the packaging gate refused it
because four Go libraries that only the Windows binaries link were missing from
`THIRD_PARTY_LICENSES.txt`, and a licence that does not travel with the binary
is a licence violation. This release adds those notices, so the gate passes and
the Windows `.vsix` ships.

No behaviour changed. A 0.1.0 install can update in place.

### Added

- **Windows (`win32-x64`) package.** Windows binaries are unsigned, so
  SmartScreen may warn on first run; that is known and accepted for the preview.
- Licence notices for the four Windows-only Go modules: `go-winio` (the
  named-pipe transport the daemon listens on under Windows), `go-strftime`
  (reached through SQLite's C runtime), and `coninput` plus `go-localereader`
  (the terminal client's Windows console input and code-page decoding).

### Fixed

- The packaging gate's notice check now has a complete answer for every module
  linked into a Windows binary, on all three shipped executables rather than the
  two inside the `.vsix`.

## [0.1.0] - 2026-10-10

The first release on the Visual Studio Marketplace, as a preview.

**Installed an earlier `.vsix` from a GitHub Release?** Uninstall it first. Those
were published as `mochiii.mochiii-vscode`; this is
`MochiiiAIAgent.mochiii-vscode`, so VS Code treats them as two extensions, and
both would register the same commands and each try to manage the daemon. A key
connected with `/connect` carries over (it is stored by the daemon); a key saved
with **Set API Key** in the old extension does not, and needs entering once more.

### Added

- **One chat across the editor and the terminal.** The panel keeps up with
  what the Mochiii terminal client adds to the same folder's chat: when the
  panel or the window gets focus, it shows what the other client said, and a
  question asked in either is answered with the other's turns in view.
- **Attachments.** Attach PDF, Word, Excel, PowerPoint and image files; their
  text is read on this machine.
- **History.** Earlier chats are kept, can be bookmarked and opened again, and
  `/compact` summarises the earlier part of a long chat.
- **`/connect`** takes an API key for any of 17 providers.
- **Specs and local models.** The `/spec` workflow, and the `mochiii.model`
  setting for a local server such as Ollama or LM Studio.
- **The agent tests its own edits** in a private working copy before offering
  them for review, and can read folders outside the project, asking each time.
- **Agent mode (MCP) can be turned on from the extension.** Set
  `mochiii.configPath` to a `models.json` of your own with agent mode enabled,
  and the extension starts its daemon with it — no need to launch a daemon by
  hand. The setting is machine-scoped, so a repository cannot choose what runs.
- The chat panel reopens after VS Code restarts, if it was open when the window
  closed.

### Changed

- Mochiii starts when you first use it (opening the chat or running a Mochiii
  command), not with every VS Code window.
- Mochiii needs a trusted workspace, and is not available on virtual
  workspaces: its daemon indexes the folder on disk and, with your approval,
  edits files and runs commands in it.
- Commands are listed under the **Mochiii** category in the Command Palette.
- A sharper, 256-pixel icon.
- The extension's code ships as one bundled file instead of 15 separate
  modules, so it loads faster.

### Fixed

- **`/mcp-server` now reports the config the daemon actually loaded**, and
  names the file, rather than always reading the one bundled with the
  extension — which could say agent mode was off while the running daemon had
  tools, or the reverse.
- **When the tool menu is capped, the chat now names the tools left out**, not
  just how many, so you can tell whether the one you need was dropped.
- **`/mcp-server` no longer counts the daemon's own tools as external MCP
  servers.** It reported "N run in external MCP servers" with N inflated by
  first-party tools; it now counts only the third-party ones.

### Security

- The API key is handed to the daemon on its standard input, never in its
  environment, so it no longer sits in `/proc/<pid>/environ`.

## [0.0.4] - 2026-09-21

The first release meant to be installed; v0.0.1 to v0.0.3 were tagged and built
but never published.

- **Everything is named Mochiii**: binaries, settings, command IDs and the
  state directory.
- **`Mochiii: Set API Key`** stores a key in VS Code's secret storage, and the
  daemon is restarted to use it. Before this a packaged install had no way to
  receive a key.
- The package carries its own daemon and embedder helper, for Linux x64 and
  Windows x64.
