# Mochiii reference

The full manual: every command, flag, setting and environment variable, and how
each part of Mochiii works. The short version — what Mochiii is, how to install
it, and the commands most people use — is the [front page](../README.md).

## Contents

| | |
|---|---|
| **Run it** | [Install, update and uninstall](#install-update-and-uninstall) · [Quick start — from source](#quick-start--from-source) · [Commands](#commands) · [Configuration](#configuration) · [Slash commands](#slash-commands) |
| **How it works** | [How it works](#how-it-works) · [Security posture](#security-posture) |
| **Work on it** | [Development](#development) · [VS Code extension internals](#vs-code-extension-internals) |
| **Limits** | [Known platform gaps](#known-platform-gaps) · [Out of scope, on purpose](#out-of-scope-on-purpose) |

---

## Install, update and uninstall

On macOS and Linux:

```bash
curl -fsSL https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.sh | sh
```

Windows (PowerShell):

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.ps1 | iex"
```

With Node.js 18 or later, `npm install -g mochiii` installs the same program on
every system: npm picks the one `@mochiii/<platform>` package that matches the
computer, and on macOS and Linux the `mochiii` command is that native binary.
Update with `npm install -g mochiii@latest`. To remove it, run `mochiii --stop`
in each project folder you used, then `npm uninstall -g mochiii`; npm stops no
background service. Remove any scheduled jobs first (`mochiii jobs remove <name>`): a job's timer outlives the program it starts.

The installers live in [`install/`](../install/) and are attached to every
release. They install the terminal app only. In order, they:

1. pick this machine's build;
2. download it and refuse to go on unless it matches the release's
   `SHA256SUMS-archives`;
3. unpack it beside the current install, check that it runs, and swap it in, so a
   failure part-way leaves the previous version working;
4. put it on your `PATH`;
5. download the code-search model.

They never use `sudo` or administrator rights, and they refuse to run as root or
elevated unless told to. Before any release is drafted, its CI runs the real
installer on Linux x64 and ARM64, macOS on Apple Silicon, Windows x64 and Windows
on ARM.

| Option (`install.sh`) | Environment variable (both installers) | Effect |
|---|---|---|
| `--version 1.1.0` | `MOCHIII_VERSION=1.1.0` | Install that release instead of the latest |
| `--no-model` | `MOCHIII_NO_MODEL=1` | Skip the code-search model download |
| `--no-modify-path` | `MOCHIII_NO_MODIFY_PATH=1` | Leave your `PATH` alone |
| `--uninstall` | `MOCHIII_UNINSTALL=1` | Remove Mochiii; keep `~/.mochiii`. Remove scheduled jobs first (`mochiii jobs remove <name>`) |
| `--purge` | `MOCHIII_PURGE=1` | With uninstall, remove `~/.mochiii` too |
| `--allow-root` | `MOCHIII_ALLOW_ROOT=1`; on Windows `MOCHIII_ALLOW_ADMIN=1` | Install even as root, or from an elevated PowerShell |

With `curl | sh`, pass options after `sh -s --`, for example
`curl -fsSL …/install.sh | sh -s -- --no-model`. `irm | iex`
cannot pass parameters, so on Windows set the environment variable first. A
variable counts only when it is exactly `1`, so `MOCHIII_PURGE=0` purges nothing.
A saved `install.ps1` also takes them as parameters (`-NoModel`, `-AllowAdmin`,
…). Until 1.2.1 the installers also installed the VS Code extension when they
found VS Code; 1.1's `--no-vscode` (`MOCHIII_NO_VSCODE`) is still accepted and
does nothing. The extension comes from the
[Marketplace](https://marketplace.visualstudio.com/items?itemName=MochiiiAIAgent.mochiii-vscode).

To update, run the install command again: it stops this install's background
service and swaps in the new version.

**Why Windows refuses an elevated PowerShell.** Installing elevated is harmless
by itself, but running `mochiii` from that same window starts its background
service elevated. The service's socket directory then belongs to Administrators,
and `mochiii` in every normal window afterwards is refused it, with a message
saying to delete the directory or run at the same elevation. After
`MOCHIII_ALLOW_ADMIN=1`, open a normal PowerShell to run `mochiii`.

**One program.** Since 1.2.0 Mochiii is one binary, `mochiii`: the terminal
app, the background service (`mochiii daemon`) and the code-search helper, with
its default configuration built in. The service's commands run as
`mochiii <command>` -- `mochiii index`, `mochiii download-model`,
`mochiii connect`, `mochiii mcp …` ([all of them](#commands)). Upgrading from
1.1.0 stops its background service and replaces its three programs and
`models.json` with this one file.

**Where things go:**

| | macOS / Linux | Windows |
|---|---|---|
| Program | `~/.mochiii/bin/mochiii` (+ link `~/.local/bin/mochiii`) | `%LOCALAPPDATA%\Programs\Mochiii\bin\mochiii.exe` |
| Keys, models, MCP servers | `~/.mochiii/` | `%USERPROFILE%\.mochiii\` |
| Chats, rules, tasks, logs | `$XDG_STATE_HOME/mochiii` or `~/.local/state/mochiii` | `%LOCALAPPDATA%\mochiii` |
| A project's index | `<project>/.mochiii/index` | the same |

**`mochiii` in a project folder** starts Mochiii's background service for that
folder if none is running: itself, run as `mochiii daemon`, never a program
found on `PATH` or in the project. The service keeps running
after the chat closes, so the next start is instant. The first run offers to
download the code-search model and to index the folder; answer `never` to stop
being asked for that folder. Other options:

- `mochiii --index` (re)builds the folder's index;
- `mochiii --no-index` (or `MOCHIII_NO_INDEX=1`) skips the offer;
- `mochiii --stop` stops the folder's background service (a chat still open there starts it again at its next question, as it does after a crash);
- `mochiii --version` prints the version.

**Troubleshooting:**

- `mochiii` prints "Note: … is your home folder, not a project folder": it
  works on the folder it starts in, and code search is never offered there.
  `cd` into a project and run it there.
- "did not answer within 30s" when starting in your home folder, mostly on
  Windows: 1.2.1 and earlier walked the whole folder before answering. Update to
  1.2.2, or start Mochiii inside a project folder.
- `mochiii: command not found` right after installing, in the terminal you
  installed from: run the `export PATH=…` line the installer printed last, or open
  a new terminal. An installer run by `curl … | sh` cannot change the PATH of the
  terminal that ran it; new terminals find `mochiii` because the installer added
  `~/.local/bin` to your shell's startup file. If it said that file cannot be
  changed (one owned by root), run the `sudo chown` line it printed, then the
  install command again.
- Code search is off on Linux: it needs glibc 2.27+ (`ldd --version`). Chat and
  agent tools work regardless. On Alpine and other musl systems the installer
  gives you a static build without code search, since the regular one cannot
  start without glibc; `mochiii index` says so.
- Code search is off on Windows: install the Visual C++ runtime from
  <https://aka.ms/vs/17/release/vc_redist.x64.exe>.
- A Windows upgrade or uninstall says "Close mochiii (process N)": a `mochiii`
  is still open in another window. Close it and run the command again; nothing
  was changed.
- A Windows upgrade or uninstall says it is "waiting for … to let go of the
  files": Windows is still holding programs that were just stopped, as Windows
  Defender scans them or, on Windows on ARM, the x64 emulator caches them. That
  usually takes under a second, and the installer waits up to 30 seconds before
  giving up with the name of whatever holds the files.
- An Intel Mac is refused: onnxruntime, which runs the code-search model, has no
  Intel Mac build.
- No warnings at install time: SmartScreen and Gatekeeper act on files a browser
  downloads, and the installers download with `curl` and PowerShell, which leave
  no such mark. The release's checksums are what make the download trustworthy.

## Quick start — from source

For working on Mochiii. Everyone else: [install it](#install-update-and-uninstall).

**Requirements:** Go 1.26.12+, and nothing else: every program is pure Go and
builds with `CGO_ENABLED=0`, so no C compiler is needed. An older Go (1.21 or
later) downloads that toolchain by itself on the first build, unless
`GOTOOLCHAIN=local` is set.

### 1. Build

One binary, built from `daemon/`, which imports the client and the helper. It
is the terminal client under any name but `mochiii-daemon`, under which it is
the background service, so the steps below run it by that name; it starts its
own embedder helper. On Windows, copy instead of linking.

```bash
(cd daemon && go build -o mochiii .)
ln -f daemon/mochiii daemon/mochiii-daemon
```

### 2. Fetch the model — once per machine

Downloads the pinned BGE model and the onnxruntime shared library into
`~/.mochiii/models/`, verifying every file's size and SHA-256. A second run
with everything present makes no network requests.

```bash
./daemon/mochiii-daemon download-model
```

### 3. Index — once per repo

```bash
./daemon/mochiii-daemon index .
```

Skipping this is not fatal: the daemon starts and answers **ungrounded**, using
no code from your repo.

While the daemon runs it watches the workspace and re-indexes about a second
after you save, create, delete, or rename a file, so ordinary editing needs no
action. Re-run `index` after changes the watcher could not see — anything done
while the daemon was stopped, such as a branch switch or a pull.

### 4. Run

Pick one of the two inference paths.

<details open>
<summary><b>Direct mode</b> — your provider key goes from this machine to the provider</summary>

```bash
# Hand the daemon your key once -- from any major provider. It works out whose
# key it is, checks it with that provider before storing it, and writes it 0600
# to ~/.mochiii/credentials.json:
./daemon/mochiii-daemon connect
# Paste your provider API key (it will not be shown): ...
#   Checking the key with https://openrouter.ai/api/v1 ...
#   Verified: the provider accepted it: key "laptop", credit limit 12.50
```

**Any major provider's key works, and there is no address to type.** The provider
is recognised from the key's own prefix — `sk-or-` OpenRouter, `sk-ant-`
Anthropic, `sk-proj-` OpenAI, `AIza` Google Gemini, `nvapi-` NVIDIA, `gsk_` Groq,
`xai-` xAI, and so on — and the key is sent to that provider and to no other.
The full list, by the name each is known by:

`openrouter` · `openai` · `anthropic` · `gemini` · `nvidia` · `groq` · `deepseek` ·
`xai` · `mistral` · `together` · `fireworks` · `cerebras` · `moonshot` ·
`huggingface` · `sambanova` · `dashscope` · `zai`

- **A key whose prefix names nobody is never guessed at.** Several providers
  issue keys that start with a bare `sk-`; such a key is sent nowhere until you
  say whose it is: `connect --provider deepseek` (or `/connect deepseek` in the
  TUI). `--api-base <url>` names any other OpenAI-compatible address.
- **For any provider but OpenRouter, `connect` also finds a model.** It asks the
  provider what it serves, sends small test requests — best candidate first —
  until one answers, and stores that list beside the key, so `/model` offers the
  provider's own models in place of `models.json`'s tiers, which name
  OpenRouter's. The answer is also what proves the key: some providers offer no
  other way to check one. It is one request, a few tokens, when the provider's
  list is what it serves.
- **A provider's list is not always what it serves.** Measured on NVIDIA with a
  real key (2026-10-05): of 59 chat models listed, most answered "not found" for
  the account or accepted the request and never replied, and a handful answered
  in seconds. So when the best candidate does not answer, up to 40 are tried,
  several at a time. Models the provider says are not there are left out of
  `/model`; ones that sent nothing back stay, marked as such.
- **Prompts go straight to your provider, under its own data policy,** and the
  client says so. The routing flags in the `zdr` block of `models.json` are acted
  on by OpenRouter only.

`connect` refuses a key the provider rejects rather than storing it, and says
plainly when it could **not** verify one instead of implying it did. Use
`connect --show` to see which key is in force (never the key itself),
`connect --forget` to remove it, and `--no-verify` on a machine with no network.
A key is deliberately **not** accepted as a command-line argument: in `argv` it is
visible to other processes through `ps` and is written to your shell history.

Environment variables still work, and a key in the environment still takes
precedence over a stored one. A program that starts the daemon can instead hand
it a key **on stdin**: `--credentials-from-stdin`, then one JSON line —
`{"api_key": "…", "api_base": "…", "provider": "…", "proxy_key": "…"}`, every
field optional, `{}` for none. The VS Code extension starts the daemon exactly
this way, so its key is never in the daemon's environment. A stdin key takes the
stored credential's place: `MOCHIII_API_KEY` in the environment still wins over
it, and while one is supplied the file `connect` wrote is not consulted. Highest
first: **`MOCHIII_API_KEY` → a key on stdin → the key `connect` stored.** A stdin
key that names no `api_base` (or `provider`) goes with whatever base is in force,
as `MOCHIII_API_KEY` does; one that names a base is sent only there. A malformed
line, or none within five seconds, stops the daemon with the reason rather than
letting it start keyless. The one case the stored credential wins:
`MOCHIII_API_BASE` naming one of the providers above with **no**
`MOCHIII_API_KEY` beside it. That can only fail — every one of them needs a key —
so a key connected for a different provider is used, with its own address, and
the daemon logs that it did. A custom address (a local server, a gateway) is
always kept, and a stored key is never sent to it.

```bash
export MOCHIII_API_BASE="https://api.together.xyz/v1"
export MOCHIII_API_KEY="sk-..."

# ...or keep them in .env (gitignored, never commit it):
cp .env.example .env && $EDITOR .env
set -a && source .env && set +a
```

```bash
./daemon/mochiii-daemon --workspace .    # terminal 1
./daemon/mochiii                         # terminal 2
```

**With no key yet, the terminal client opens on the setup** rather than the
chat: choose a provider, paste its key, choose a model — the same three steps
`/provider` runs at any time ([details](#slash-commands)). Esc skips to the chat;
a key is then asked for when you send your first question. With a key already
in force it opens on the chat, and the line under the prompt says which model
and provider that is.

**Those two commands start with agent mode off:** the model is given no tools,
so it cannot read a file it was not handed, propose an edit through a tool, run
a test, or search the web. To get the tools, start with the agent config
instead — either run [`./run-tui.sh`](../run-tui.sh), which builds and starts both
halves for you, or add `--config models.agent.json` to the daemon line. Two of
those tools reach the internet; read
[what that config allows](#modelsagentjson--agent-mode-and-the-one-setting-that-reaches-the-internet)
first.

</details>

**VS Code users skip terminal 1.** The extension manages the daemon itself —
it probes the per-workspace lockfile, adopts a daemon that answers a handshake,
and starts one only when nothing does.

Stop the daemon with Ctrl-C; it removes its socket and lockfile on the way out.
If it is ever killed outright, the next start detects that nothing is listening
on the leftover socket, removes it, and binds a fresh one.

---

## Commands

These are the background service's commands. An installed copy runs them as
`mochiii <command>`; `mochiii daemon <command>`, and the binary run under the
name `mochiii-daemon`, take them too.

| Command | Purpose |
|---|---|
| *(none)* | Run the daemon in the foreground |
| `index <path>` | Build the vector + lexical index for a workspace |
| `retrieve --workspace <p> --k N <query>` | Query the index and print top-k hits |
| `edits apply [--workspace p] [file\|-]` | Apply SEARCH/REPLACE blocks, or a unified diff, from a response |
| `edits undo [--workspace p] [--session ts] [--force]` | Restore a backup session |
| `mcp list [--config p]` | Show what agent mode would advertise, and its policy |
| `mcp add <name> [--env NAME] [--in-project] -- <command> [args…]` · `mcp remove <name>` | Add or remove an MCP server of your own ([agent mode](#agent-mode)) |
| `download-model` | Fetch the pinned BGE model + onnxruntime library |
| `helper-smoketest <text>` | Spawn the helper, embed one string, shut down |

**Headless runs.** `mochiii -p "<question>"` with `--allow`, `--output`,
`--task`, `--plan`, `--max-calls`, `--timeout`, `--max-tokens`, `--max-usd`,
`--model`, `--trust-project`, `--skill`, `--save` or `--keep-daemon` runs unattended, for scripts
and CI: every question is answered from `--allow`, the daemon refuses what an unattended run may
never do and ends it at its limits, and the exit code is 0 done, 1 error, 2 usage, 4 a flag was
missing, 5 not finished (a limit, or an unfinished `--task`), 130 interrupted. `--output
stream-json` writes one JSON object per event; text piped in is attached to the question; a run
stops the background service it started. [`HEADLESS.md`](HEADLESS.md) has the flags, the JSON and
a GitHub Actions sample. A run with no key stored stops before sending (`error:no_key`). `mochiii jobs add <name> --schedule "weekdays 09:00" -p "…"` runs one on a schedule, by the system's own timer (Linux, macOS, Windows); `mochiii jobs` lists them, `run`, `show [--diff]` and `remove` the rest ([`SCHEDULER.md`](SCHEDULER.md)).

**Daemon flags**

| Flag | Effect |
|---|---|
| `--workspace <path>` | Which repo grounds answers (default: cwd) |
| `--config <path>` | Path to `models.json` (default: one beside the binary, or one directory up, else the copy built into it; `./models.json` only under `go run`) |
| `--model <slug>` | Override the resolved slug (testing only) |
| `--system-prompt <path>` | Use this file instead of the prompt compiled into the binary |
| `--log-file <path>` | Tee logs to a size-rotating file as well as stderr |
| `--no-context` | Disable retrieval for the daemon's lifetime |
| `--debug-context` | Log the full content of every retrieved chunk |
| `--no-rerank` | Bypass fusion and class re-ranking; raw similarity order |
| `--credentials-from-stdin` | Read one JSON line of credentials from stdin at startup — `{"api_key", "api_base", "provider", "proxy_key"}`, all optional — instead of a key in the environment, which stays readable in `/proc/<pid>/environ` for the daemon's whole life. The VS Code extension starts the daemon this way. `MOCHIII_API_KEY` in the environment still wins. A malformed line, or none within 5 s, is fatal; stdin is never read again. |
| `--no-scrub` | Disable the HEURISTIC secret scrubber (prefixed key shapes). It does **not** disable literal redaction of this daemon's OWN credentials — the key it holds, and its encodings, are always removed from tool results, chunks, prompts and logs, and an outbound web call carrying one is always refused. That is exact-value matching with no false positives, so there is nothing to silence. |

---

## Configuration

Credentials and model selection live in two different places, deliberately.

### Environment — credentials only

The daemon reads plain environment variables and never parses `.env` itself.

| Variable | Meaning |
|---|---|
| `MOCHIII_API_BASE` | Base URL of an OpenAI-compatible API. **Optional** — unset, the daemon defaults to `https://openrouter.ai/api/v1` and logs that it did (`daemon/main.go:142`). A malformed value is still fatal. *(This row read "**Required** — the daemon refuses to start without it" until 2026-09-21. That stopped being true on 2026-09-15, when `22b3021` gave the daemon a default — the fix for the item-41 first-run outage.)* |
| `MOCHIII_API_KEY` | Sent as `Authorization: Bearer`. May be unset for local servers that need no key, or when a key has been stored by `mochiii-daemon connect` — this variable **takes precedence** over the stored one, and over a key handed over on stdin (`--credentials-from-stdin`). A variable the daemon starts with is readable in `/proc/<pid>/environ` for its whole life; a launcher that can should use stdin, as VS Code does |
| `MOCHIII_MODEL` | One model, named the way the server at `MOCHIII_API_BASE` names it (e.g. `qwen2.5-coder:7b` for Ollama). **Replaces every tier in `models.json`** — for a local server, which knows none of those names. VS Code: the `mochiii.model` setting |

**A model server on your own machine** (Ollama, LM Studio, llama.cpp, vLLM) needs
no key. In the terminal app, pick **On this computer** from `/provider`, or run
`/connect local`: Mochiii looks for a server on `127.0.0.1` at each one's usual
port (11434, 1234, 8080, 8000), tells them apart by what they serve rather than
by the port, lists their models, and connects with no key and without trying a
model (each try would load one into memory). `/connect http://localhost:<port>/v1`
connects to one elsewhere on this machine. Outside the app:
`MOCHIII_API_BASE=http://localhost:11434/v1` and `MOCHIII_MODEL=qwen2.5-coder:7b`.
A local server also gets five minutes, not sixty seconds, before its first token
— a CPU model reading a long prompt is silent, not stalled.

What the terminal app does differently for a model on this computer:

- **No tools until `/agent on`.** The model gets the code Mochiii searched for,
  and no tools.
- **`/agent on` checks the model first (1.4.0).** Whether a model can use tools
  depends on the model, not on its size or on its server's label: measured on
  2026-10-24, `qwen2.5-coder:3b`, which Ollama lists as able to use tools, made
  no valid tool call in 15 tries. So Mochiii tries the model, up to three times,
  with one tool and a question only that tool answers, on this computer. It then
  works in one of three ways, shown on the line under the prompt:
  - **Full agent**: the model's window is 24,576 tokens or more, and when
    given the full agent's own instructions and tools and asked about code it
    has not seen, it looked the code up in all three tries instead of guessing.
    It gets the full instructions and tools. Measured on 2026-10-24,
    `qwen2.5-coder:7b` passed an easier version of this stage and then, as the
    full agent, called no tool at all; asked this way it guessed 5 times in 5.
  - **Compact agent**: the model called the tool with short instructions, and
    its window is 8,192 tokens or more, but either the window is under 24,576
    or the model did not call the tool under the full instructions. It gets
    short instructions and five tools (`read_file`, `search_code`,
    `list_directory`, `propose_edit`, `run_command`). The full agent's first
    request alone is 6,000–7,000 tokens, and measured on 2026-10-24,
    `qwen2.5-coder:7b` called tools under short instructions but never under
    the full ones (0 of 6).
  - **Chat**: the model did not call the tool, its server says it has no tools,
    or its window is under 8,192 tokens. It answers with your code, and any
    edit it proposes is shown for review.

  The check is kept per model and window in `local-models.json`. A model given
  a bigger window is checked again, and `/agent check` repeats the check. On a
  laptop's CPU it can take a few minutes for a model with a big window (4 min
  28 s for `qwen2.5-coder:7b` at 24,576 tokens), and questions are answered
  without tools until it is done. A
  call the model writes as JSON text in its answer, instead of in the server's
  tool-call format, is run as the call it names, with the same approvals. It
  is not shown: from a `{` or a code fence, the answer is held for the few
  characters that tell whether a call starts there. A call and anything after
  it in that reply are dropped, and what came before stays.
- **Two unusable tool calls in a row end the turn's tools.** A call is unusable
  when it names a tool that is not offered, its arguments are not a JSON object,
  or it leaves out an argument the tool requires. After two in a row, the rest
  of the turn is asked with no tools and told to answer from what the model has
  already read, and you are told once (`local_tools_stopped`). A call that can
  run, even one that fails or that you refuse, starts the count again.
- **No internet tools until `/web on`,** even with agent mode on: `web_search`,
  `web_fetch` and `github` are neither offered nor run (`CapNoNetworkTools`).
- **A server that refuses tools gets the question without them.** Ollama
  refuses any request with tools for a model that has none, and vLLM refuses
  one unless it was started with `--enable-auto-tool-choice` and a
  `--tool-call-parser`. Such a question is asked again with no tools, you are
  told once, and that model is asked without tools from then on.
- **Requests every local server accepts.** A server identified as Ollama,
  LM Studio, llama.cpp or vLLM gets the plain OpenAI request. Its output cap
  leaves the prompt room in the model's window, because vLLM refuses a request
  whose prompt and cap together exceed it. Thinking that a model writes into its
  answer as `<think>…</think>` is shown as thinking, not as the answer.
- **The code is fitted into the model's context window.** Ollama gives a model
  4,096 tokens unless started with `OLLAMA_CONTEXT_LENGTH`, and drops what does
  not fit without an error (a 4,893-token request arrived as 2,050). The app
  reads the window from the server (Ollama `/api/ps`, LM Studio
  `/api/v1/models`, llama.cpp `/props`, vLLM `max_model_len`), cuts the code it
  sends to fit, and says so once, with how to give the model more room.

**Pick a model of 7B or more.** The 3B model answered the same question about a
two-file project right once in three runs; the code it was sent was the same
each time. The pipeline works with any size; the answers need a bigger model.

The two choices are kept in `local-models.json` in the app's state folder. The
VS Code extension asks for none of this and is served as before.

A stored credential (`mochiii-daemon connect`) fills in only what the
environment did not say, **and only for the address it was saved for** — a
stored OpenRouter key is never sent to a local server.

### `models.json` — model tiers

The model slug lives in [`models.json`](../models.json) rather than an environment
variable, since it is not a secret and is useful under version control.

```json
{
  "config_version": 1,
  "default_tier": "deepseek_v4_pro",
  "tiers": {
    "primary":         { "slug": "deepseek/deepseek-v4-flash", "active": true },
    "minimax_m3":      { "slug": "minimax/minimax-m3",         "active": true },
    "deepseek_v4_pro": { "slug": "deepseek/deepseek-v4-pro",   "active": true }
  }
}
```

Nine tiers ship active, defaulting to `deepseek_v4_pro` (DeepSeek V4 Pro). It was
chosen by measurement, not by price: on the 14-task eval it passed 50 of 56 trials at a
median of 51 seconds a task. DeepSeek V4 Flash (`/model primary`) costs about a fifth as
much per task, but could reach at most 38 of 56 and took 4–5 times as long. See
[`docs/AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md).
`ghost_text` and `reasoning` ship inactive. Startup fails fast, with a specific
error, if the config is missing or malformed, or if any tier marked `active` has
a missing or empty slug.

A tier can also carry two settings of its own:

```json
"primary": { "slug": "deepseek/deepseek-v4-flash", "active": true,
             "reasoning_effort": "medium", "provider_sort": "throughput" }
```

- `reasoning_effort` (`low` · `medium` · `high`) asks that tier's model to think before it
  answers.
- `provider_sort` overrides `zdr.provider_sort` for that tier: `price` picks the cheapest
  host, `throughput` the fastest.

Both are left out by default, and the request is then byte-for-byte what it was before.
An unsupported effort is dropped with a warning.

Every request carries `max_tokens`, 32768 by default, so no single call can run away. At
that cap an answer ends as "cut off", and you can ask the model to continue. A tier can
lower it with `max_output_tokens`. Values above 32768 are clamped with a warning. Which settings actually help
is measured, not assumed: see [`docs/AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md).

The `zdr` block resolves to the provider-routing object sent on every request: an
absent or legacy block resolves to `zdr: true`, `data_collection: "deny"`. Only
OpenRouter acts on these flags; any other provider keeps prompts under its own data
policy. Also configurable here: `retrieval.disabled`,
`retrieval.rerank_disabled`, `retrieval.context_budget_chars`, `no_scrub`, and
the whole `mcp` block ([agent mode](#agent-mode)). Unknown keys are warned about,
never silently ignored.

#### `models.agent.json` — agent mode, and the one setting that reaches the internet

`models.agent.json` is `models.json` plus an `mcp` block, and it is what
[`run-tui.sh`](../run-tui.sh) uses by default. Two of the tools it enables —
`web_search` and `web_fetch` — **send text to a third party over the internet**,
and both ship as `"allow"`, meaning they run without stopping to ask **where the
call cannot carry what the model has read**:

```json
"mcp": { "builtin": { "tools": {
  "web_search": "allow",
  "web_fetch":  "allow"
} } }
```

That is a deliberate default: an assistant that cannot look anything up answers
questions about the changing world from a frozen memory, confidently and without
saying so, which is worse than the exposure. The daemon prints one line at every
startup naming exactly which tools do this and how to undo it. Change both values
to `"ask"` and every call stops for a human first — the prompt shows the outgoing
text in full before anything is sent.

**What `"allow"` covers.** Every web search and page fetch runs without asking,
including after the agent has read your files or a page (owner's decision,
2026-11-21; from 2026-10-07 until then, a search after a read and a fetch of an
address the agent wrote were asked about). Set a tool to `"ask"` to see every
call. A fetch address is checked like a query: a secret-shaped value in it, or
one longer than an address needs to be, is refused (`daemon/webegress.go`).

What the daemon does and does not promise on this path: secret-shaped values are
stripped from the query before it leaves (other text the agent read is not, so a
planted instruction can make a call carry it), private and link-local addresses are
refused, and fetched pages are fenced as untrusted data that the model may quote
but never obey. It cannot vouch for the far end. See
[`SECURITY_MODEL.md`](../SECURITY_MODEL.md).

**What you see under an answer that used the web.** The daemon lists the pages
it read for that answer, itself, as the last lines of the answer:

```
Sources (pages read for this answer):
- gov.uk — <https://www.gov.uk/government/people/...>
- en.wikipedia.org — <https://en.wikipedia.org/wiki/...>
```

It says *read*, not *used*: the daemon knows which pages it handed the model,
not which sentence came from where. It shows addresses and never page titles (a
title is a stranger's sentence, and the block is saved with the answer), at most
five, with anything a terminal or a renderer would act on percent-encoded
(`daemon/websources.go`). The block is part of the saved answer, so a chat opened
later is as checkable as it was on the day.

The model is asked to name its sources in words and to write no reference marks.
Models trained with a browsing tool write them anyway — `【0†L1-L4】`, an address
or a site's name inside those brackets — and no client here can open one. So the
daemon takes them out of the answer as it streams (`daemon/citemarks.go`): a
pointer is removed, and anything written in words inside the brackets — an
address, a name — is kept, in ordinary parentheses. `【 】` are everyday
punctuation in Chinese, Japanese and Korean, so a conversation with any of those
in it keeps its brackets, apart from pointers. Code blocks, inline code and edit
blocks are never touched.

Measured on 2026-10-07 with one model (`nvidia/nemotron-3-super-120b-a12b`),
twenty questions, three runs before and five after (one of those the fact
questions only). Before, 16 of 24 answers about current facts held such
brackets; over all the runs the model wrote them in five shapes. The new wording
alone did not stop them — the model went on writing them in about half its
answers — so the filter is what removes them: the last run had none on screen,
and the 128 answers recorded before it, replayed through the filter, have none.
Every answer that used the web ended with the block (41 of 41), and a scripted
run against the real web confirmed the block lists exactly the pages the model
was handed. Answers got shorter: the median fact answer went from 363 to 232
characters, the median answer to a coding question from 1,452 to 504. The cost
is 242 more input tokens on every model call (4,139 to 4,381 for the opening).

### Slash commands

Type `/` in the TUI or the VS Code chat for the menu. Local commands run in the
client; steered commands send a task preamble to the model, and the long-task
commands send a mode the daemon enforces ([Long tasks](#long-tasks)).

```text
/model                 # TUI: choose the model from a list (VS Code: prints the tiers)
/model list            # TUI: print them instead
/model minimax_m3      # select one by name; the TUI's choice is remembered across restarts
/model clear           # back to the default

/provider              # TUI: choose a provider, paste its key, choose a model
/provider nvidia       # skip the list (TUI); or /provider <its API address>
/account               # TUI: the provider, key and model in use, and what was spent
/connect               # the same screens as /provider, under their older name
/connect local         # TUI: find a model server on this computer (also: ollama, lmstudio, llamacpp, vllm)
/connect http://localhost:8080/v1   # TUI: a server on this computer at that address, no key
/agent on              # TUI: tools for a model on this computer (off until turned on); checks the model first
/agent check           # TUI: check again what the model in use can do
/web on                # TUI: let those tools reach the internet (off until turned on)
/connect show          # which key is in force (masked — never the key itself)
/connect forget        # remove the stored key · /connect backup <provider>: a second key, asked only when the first can't answer (show, forget; PROVIDER_FALLBACK.md)

/mcp                   # (TUI) a panel of your MCP servers: paste JSON to add, fix, pause, remove
/mcp-server            # the tools the running daemon offers, and its MCP servers
/mcp-server add files npx -y @modelcontextprotocol/server-filesystem ~/notes
/mcp-server remove files   # (TUI) add or remove an MCP server of your own

/spec add a --verbose flag   # write a spec (specs/<name>.md) and review it
/spec build            # build the active spec: tests first, live task list
/spec check            # grade the project against every success criterion
/spec use <name>       # /spec off, /spec show -- choose the active spec

/team <question>       # researcher -> coder specialists (/team:planner,coder …)

/debug <issue>         # long task: reproduce, localize, fix at the root, verify
/fix <bug>             # long task: reproduce, fix, verify
/refactor <change>     # long task: green baseline, small steps, each built and tested
/hunt <area>           # long task: real bugs only, each proved by a failing run
/task <goal>           # any long task
/task                  # where it stands · /task resume [note] · /task review · /task discard
/task budget 45m $1 200  # this session's budget: minutes, dollars, model calls

/usage                 # tokens and cost this chat/session, and how full the context is
/budget                # this session's and today's spend against their limits
/budget more           # allow another allotment of a limit that is near or reached · /jobs [name]: this project's scheduled jobs, a run's answer
/save [name]           # keep this chat; saving again later updates it
/resume my-name        # continue a saved chat, by its name or its number (/resume 2)
/resume                # which chats there are to continue
/history               # the same list; ⚠ marks work left half done
/history 2             # read saved chat 2
/history delete 2      # delete it (its number, or its whole name)

/remember tests here are run with make check   # (TUI) keep a rule for this project
/rules                 # (TUI) the saved rules, numbered, and the file they are kept in
/forget 2              # (TUI) remove rule 2
/instructions          # this project's MOCHIII.md, or a way to write one
/commands              # your own commands from .md files, and this project's
/github                # (TUI) Mochiii's GitHub account and this project's repository; /github connect
/issue 104             # (TUI) an issue and its comments, attached to your next question
/pr 31 log             # (TUI) why a pull request's CI failed, attached to your next question

/help /mcp-server /explain /test /doc /security
/review /plan /run /clear /rewind /undo /compact /context /git /init /search /mouse /copy /exit
```

**Usage.** `/usage` answers from the provider's own bill, not an estimate. It shows
tokens in (and how many were cached), tokens out, and dollars, for this chat and for
the whole session. It also shows the size of the last context sent against the model's
window, taken from `context_window` in `models.json`. It answers locally, so it costs
no model call. A bare `/word` that is not a command is answered locally too, instead
of being sent to the model.

**Budget.** The daemon adds up what every model call bills — tokens always, dollars
where the provider reports them — against two limits: this **session's** (one run of
the client) and the **day's** (every project on this machine). The defaults are
3,000,000 tokens or $1 a session and 15,000,000 tokens or $5 a day, set under
`mcp.budget.spend`. At 80% you are told once. At a limit Mochiii **stops and asks**:
the turn in flight ends with a summary of what it did, and the next question is
refused before it reaches the model, until you type `/budget more` to allow another
allotment. A long task stops the same way and is saved for `/task resume`. `/budget`
shows where both stand; like `/usage`, it costs no model call. The VS Code client
sends no session yet, so only the day's limit holds it, and it is raised there in
the configuration.

**Chat history.** A chat is kept only if you save it with `/save` (`/save my-name` to
name it), so disk use stays your choice. `/clear` and ctrl+n both start a new chat and
discard the current one: it leaves the screen, it is no longer sent to the model, and a
later `/save` will not write it. On a chat that is not saved, either one asks first, in
the prompt's box — **"This chat is not saved. Save or clear?"** — and one key answers:
`s` saves the chat and then starts the new one, `c` clears without saving, Esc keeps the
chat. If the save fails, nothing is cleared. **Every launch starts a new chat.** Before the
screen opens, Mochiii erases the chat it was holding for the folder, so the prompt is
empty; only a chat you saved is kept, and `/resume` brings it back. Leaving on purpose asks
first when the chat is not saved — **"This chat is not saved and will be erased. Save or
quit?"** — `s` saves and then quits, `q` quits and erases it, Esc stays, and ctrl+c again
quits and erases. ctrl+c and `/exit` ask the same. Closing the terminal window cannot ask,
so a chat left that way is erased by the next launch. The VS Code panel has its own chat
(since 1.6.0), so a new launch leaves the panel's chat as it was. If the daemon does
not answer when the old chat is to be erased, the launch shows that chat as it was and says
so in one line: when it began, how many turns it holds, how many of them are on screen, and
whether it is saved. Everything stays on this machine:

- **Where:** saved chats live in `~/.local/state/mochiii/history/`, one gzipped file per
  chat, never inside the project. Under it each workspace has one folder per kind of
  client (`terminal`, `vscode`), so the terminal's `/history` and the editor's are
  separate lists. Chats saved before the split were copied into both.
- **Which chat:** `/resume`, `/history` and `/history delete` take the chat's number
  in the list or the name it was saved under (`/save test1`, later `/resume test1`).
  Case does not count, and the start of a name is enough to read or resume when it
  fits only one chat; deleting needs the whole name. If two chats share a name, both
  are shown and the number decides. `/history save` and `/history resume` are the
  same two commands under their older names.
- **Saving again:** after more work, `/save` updates the chat's saved copy
  instead of adding a new one, and an update only ever adds: the copy keeps every
  turn it already held. `/resume` keeps the saved copy, and asks first
  if the chat on screen is not saved.
- **How much is kept:** at most 50 chats per project and 20 MiB for the whole folder.
  If a save pushes out the oldest, it tells you. One saved chat holds at most 8 MiB of
  text. The chat in progress keeps its newest 1000 turns and is never trimmed by age.
- **Half-done work:** `/history` flags it with ⚠: a last answer that did not finish, or a
  spec that still has open criteria.
- **Deleting:** `/history delete <n>` removes one chat. To remove all of them, delete the
  folder.

The `/spec` family is the spec-driven workflow — decide what to build, build to it,
check the result against it: [`docs/SPEC_WORKFLOW.md`](SPEC_WORKFLOW.md).

**Which to use**, measured on the task-success eval with hidden tests
([`docs/AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md)):

- **With a spec active, just ask.** An ordinary turn passed 12/12 spec tasks, and
  `/spec build` passed 10/12.
- **`/team` when one more solved task is worth the price.** It passed 24/28 against a
  single agent's 23/28: one trial ahead, at 1.5× the tokens and 2.3× the time.

`/connect` is the in-client half of [`mochiii-daemon connect`](#4-run). It
takes the key at a masked prompt rather than as an argument, because an argument
would be left in the transcript and sent on with your next prompt. In both
clients the daemon verifies the key, stores it and starts using it **without a
restart**. A key from whatever started the daemon — `MOCHIII_API_KEY` in its
environment, or a key VS Code handed it on stdin from SecretStorage — still wins
over a connected one; VS Code then drops its own key and restarts the daemon so
the connected one takes over, and `/connect show` says when an environment key
is what is in force.

**Provider, key, model — three screens (TUI).** `/provider` (or `/connect`)
opens a list of the providers; type to search, Enter to pick. The next screen
takes that provider's key at a masked prompt and says where it is about to be
sent. The daemon checks it — for any provider but OpenRouter by finding one of
its models that answers, see [direct mode](#4-run) — and the last screen lists
the provider's models. Enter on another makes it the model; Esc keeps the one in
use. The same three screens are what the client **opens on** when no key is in
force; Esc there skips to the chat.

- **Each screen marks where you are.** The provider in use and the model in use
  are marked `● (current)`, and each list opens on it.
- **`/model` opens the model list by itself**, with no key to paste: it is the
  third screen, for the provider already in use. `/model list` prints the
  models as text instead.
- **Changing the model does not ask for the key again.** Pick the provider you
  are already on and press Enter on the empty key field: the key in use is
  kept, and the model list follows.

**`/account` (TUI)** shows what the client is connected to: the provider and its
address, the key in force (masked) and where it comes from — stored on this
machine, the daemon's environment, or the proxy — the model, whether a restart
will remember it, and this session's and today's spend against their limits. It
asks the daemon only; nothing is sent to the provider.

**Your questions in the chat (TUI)** are shaded bars the width of the window,
starting with `➤`; Mochiii's answers start with `↬`, on the terminal's own
background. While a turn runs, the chat ends in a spinner line — "thinking…"
until the answer begins, "working…" after — with the key that stops it.

**A long prompt grows downwards (TUI)**: past the width of its row it wraps at
spaces onto more rows, up to six (a quarter of a short window), showing the rows
around the cursor beyond that; it is one row again once sent.

**The prompt sits between two rules (TUI)**, after a `➤`, the width of the
terminal, so where to type is set apart from the conversation above it. The
rules are blue while the client is waiting for you — a prompt to type, a tool
approval to answer — and grey while a turn is running. A terminal under 12 rows
keeps the bare prompt and gives the rows to the answer.

**Under the prompt (TUI)**, as the window has room: the model, its provider, a
bar showing how full the model's context was at the last request (amber from
75%, red from 90%; the count alone when the model's limit is not known) and the
session's cost; whether auto-approve is on; then the keys. In the bottom right
corner: the project's folder name (never a git branch), and under it your user
and machine name. Neither is ever shortened into the text to its left: in a narrow
window it is cut with "…", or left out.

**Auto-approve (TUI)**: `ctrl+space`, or `/auto` (`/auto on`, `/auto off`) where
the terminal or the system takes that key — a Mac switches keyboard language
with it. While it is on, a tool call that would ask runs as if you had pressed
`y`, and edits are applied without the review, backups kept (`edits undo`
restores them); each call shows as its own line (`● Run …`), and the edits'
summary names every file. It follows the one rule VS Code's Auto follows,
decided by the daemon (`daemon/autorule.go`): reading, searching and editing in
the project, and Mochiii's own web reads, run without asking; a command, a read or
an edit outside the project, another program's tool, a language-server launch and
anything naming `MOCHIII.md` still ask, as does everything when the project is your
home folder. Calls Mochiii refuses stay refused, and the daemon refuses an
auto-approve yes its rule did not give. It is
off every time Mochiii starts; the line above the prompt shows `▸▸ auto` while it
is on.

**The first screen (TUI)** is the lotus, what to do, and the prompt under them
in the middle of the window, ready to type into. The first thing you send ends
it; from then on the prompt and the two lines under it (the model, the keys)
stay at the bottom of the window, with the chat above them.

**Selecting and copying (TUI).** The chat is printed into the terminal itself,
the way Claude Code prints its conversation: each message goes into the
terminal's own scrollback once it is finished, and only the part that can still
change — the answer being written, a question waiting for you, the prompt —
is redrawn at the bottom. A long answer goes in a paragraph at a time while it
arrives. So the terminal's scrollbar and mouse wheel move through the whole
chat, and a drag selects any length of it (the terminal scrolls when the drag
reaches its edge; or click at the start and shift+click at the end). Then press
the terminal's copy key, `ctrl+shift+c` (`cmd+c` on a Mac). Nothing has to be
installed for it. The chat stays in the terminal after Mochiii quits.

The chat starts on a clean terminal: what was on screen and in the terminal's
scrollback before it opened (the command that started it, "Starting Mochiii
for …") is cleared, the way the `clear` command clears it. A startup line that
was news rather than progress — this folder is not a project, another install
is answering, indexing failed — is shown on the first screen and printed as the
chat's first line.

- **`ctrl+↑` / `ctrl+↓`** (or `alt+↑` / `alt+↓`) go back through the prompts you
  sent, as in a shell.
- **`ctrl+shift+v`** (`cmd+v` on a Mac) pastes. `ctrl+v` pastes only where a
  clipboard program is installed, and attaches a picture the clipboard holds.
- **`/copy`** prints the whole chat again with no line cut at the window's edge,
  so a copied paragraph stays one line.
- **`mochiii --fullscreen`** (or `MOCHIII_FULLSCREEN=1`) draws the chat on the
  terminal's full screen instead, as before 2026-11-21, opening on the splash. That screen has no
  scrollback: ↑ / ↓ and the wheel scroll the chat, a drag selects only what is
  on screen, and `/copy` shows the whole chat on the normal screen for copying
  (`esc` returns).
- **`/mouse`** gives the mouse to the app instead of the terminal; selecting then
  needs shift+drag. `/mouse` again gives it back.

`/help` lists the keys, and [ADR-001](ADR-001-mouse-capture.md) records why
they are what they are.

**The line under the prompt (TUI)** names the model and the provider all the
time, and adds the session's tokens and cost once there are any:
`z-ai/glm-5.3 · NVIDIA · 3.8K tokens · $0.0027`. It reads the daemon's own
answer about what it is sending to, so with a key in the environment it names
that key's provider, not the stored one's.

At the right end of the same row is who is running the client and on which
machine, as a shell prompt writes it: `ravi@laptop`. The name is read from the
operating system when the client starts and is only drawn on that row — it is
not sent to the daemon or to any provider. The line comes first: in a narrow
terminal the name is cut, or left out, before the line is shortened.

- **Paste a key from any major provider and it is ready** is still one Enter
  away: the list's first row is "Any key", which asks for the key and nothing
  else, and the daemon recognises the provider from it.
- **A key is only ever sent to the provider that issued it.** Pick Groq and
  paste a key that starts `nvapi-`, and it is checked with NVIDIA; the screen
  says so. A key with a bare `sk-` prefix, pasted under "Any key", is sent
  nowhere: the list comes back cut down to the providers it could be from.
- **A refused key is refused by name** ("refused by NVIDIA"), changes nothing,
  and leaves you on that provider's key screen to try again.
- **The model you pick is remembered.** It is stored beside the key, so it is
  still the model after a restart, and `/model <name>` is remembered the same
  way. `/model clear` goes back to the model the daemon found. With a key from
  the environment there is no stored key to keep it beside, so the choice
  lasts until the daemon stops — and the client says which you got. A new
  key does not change it either: after `/connect`, the report says your
  prompts still go to the model you picked, and names the model the key was
  tested on.
- **Nothing pasted into the provider list is shown.** A paste there is as
  likely as not the key, so it is not taken.

`/provider <provider>` or `/provider <address>` skips the list. VS Code's
`/connect` opens the same three steps in a pop-up over the chat (a provider, its
key, then a model), and `/connect <provider>` skips the list; VS Code has no
`/provider`, and its `/account` opens the Account page.

**An answer is drawn as markdown, in blue and grey (TUI).** A model writes
markdown, and the TUI draws it instead of printing its punctuation:

| In the answer | On screen |
|---|---|
| headings, `**strong**`, a table's header row, list markers | blue, bold |
| `*emphasis*`, `` `code` ``, links | steel blue |
| the answer's own words | grey |
| table borders, rules, quote bars, code fences | dim grey |

A table is boxed to fit the terminal; when it cannot fit without breaking its
words it is listed row by row instead, with nothing dropped. A link shows its
address after its text. **Code blocks and edit blocks are shown character for
character** -- what you copy out of the terminal is what the model wrote. Text
that only looks like markdown is left alone: `5*3 = 15`, `snake_case`,
`__init__`, `**kwargs`. `NO_COLOR=1` turns the colour off and keeps the layout.
The output of local commands (`/help`, `/git`, …) is not markdown and is shown
as written. None of it is part of the conversation: the model is not shown
`/help` as something it said. What `/git` and `/search` print is the exception
with a purpose -- it is sent to the model **once**, with your next question,
marked as command output rather than as your words or its own, so "write a
commit message for this" works without the file names in a repository being
replayed as the model's voice on every turn after.

**A tool call is one line (TUI).** In agent mode, each call the model makes is
drawn as one line: what was done, to what, and how much went back to the model.

```text
● Read   clients/tui/chat.go · 17 KB
● List   clients/tui · 2 KB
○ Run    go test ./... …
● Read   missing.txt · failed: no such file
```

- **The target is in blue:** the file, folder, command, search or address the call
  acted on.
- **The size is what went back to the model** after secrets were scrubbed and long
  output was cut. In agent mode, that is what leaves the machine. A call that
  took a second or more shows its time too.
- **A hollow dot** means the call is still running.
- **Red means it did not happen:** a call that failed is red, and so is one that
  was not run because you declined it or it was not allowed (marked `✗`). Its
  glyph, target and reason are red, so blue only ever means the call was done.
- **Calls one after another are stacked** with no blank lines between them, and
  the answer comes below the calls it reports on.
- **An edit reads `Edit`, or `Write`** when it makes a new file. A tool from an
  MCP server keeps its own name (`notes__search`).
- **Each call stays on one row:** the reason is shortened first, then the target.

**When the provider rate-limits.** A provider that answers "too many requests"
(HTTP 429) is waited out rather than given up on.
- **The waits:** up to five tries, waiting 5 seconds and doubling up to 30, with
  the provider's `Retry-After` followed up to that, and about 75 seconds in all.
  Other failures worth retrying get three quick tries, as before.
- **What the TUI shows:** in an agent turn, the wait where "thinking" is,
  counting down: `⏳ rate-limited — trying again in 5s`. Nothing of it stays in
  the chat.
- **What VS Code shows:** each wait as a step of the turn's work.
- **If the provider still refuses:** the turn ends and says the rate limit is
  why. A task stopped part-way keeps everything it did. `/model` can switch to
  a model with more room.

---

## How it works

### The shape

```
protocol/        wire types + version handshake + socket discovery
editapply/       the SEARCH/REPLACE apply engine (parse, confine, verify, back up)
daemon/          the long-running process: index, retrieval, memory, agent loop
helper/          embedder subprocess — CGO is confined entirely to here
clients/tui/     the chat TUI, and the one-shot CLI path
clients/vscode/  the VS Code extension (TypeScript)
proxy/           the managed-tier proxy in front of OpenRouter
```

`go.work` ties the first five Go modules together. **`proxy/` is a separate
module with zero third-party dependencies, deliberately** — it is the only
internet-facing component. `mcp-servers/` is still a stub; the built-in tools
live in the daemon.

### A prompt's journey

```
  TUI / VS Code / CLI
        │  ① handshake → PersistedHistory
        │  ② PromptRequest
        ▼
  ┌──────────────────────────────────────────────┐
  │ DAEMON  (your machine)                       │
  │  ③ hybrid retrieve: vectors + FTS5, RRF-fused│
  │  ④ scrub secrets from prompt and chunks      │
  │  ⑤ wrap in <retrieved_context> delimiters    │
  │  ⑥ stream GroundingInfo to the client        │
  └──────────────────────────────────────────────┘
        │  ⑦ one inference turn (agent mode: one per step)
        ▼
        ▼
   Model provider ──⑧ SSE tokens, streamed back unbuffered──▶ client
```

Everything above the inference call stays local: indexing, embeddings, retrieval,
memory, and backups never leave the machine.

### Transport

**No TCP and no network listener** — a local socket is the only surface.

The daemon binds a Unix domain socket at `0600` inside a `0700` per-user runtime
directory, or a named pipe on Windows, and writes a JSON lockfile beside it
recording the address and PID. Clients read that lockfile; there is no other
discovery mechanism and nothing is guessed. Connections are peer-authenticated
against kernel-supplied credentials — `SO_PEERCRED` on Linux, `LOCAL_PEERCRED` on
macOS — and a peer whose UID is not yours is refused.

Messages are newline-delimited JSON: `HandshakeRequest` → `HandshakeResponse`
(carrying `PersistedHistory`; the connection closes here on a protocol-version
mismatch) → `PromptRequest` → `GroundingInfo`, then `TokenResponse` messages
until one carries `done`. Exact structs: [`protocol/protocol.go`](../protocol/protocol.go).

### Retrieval

`index` walks the workspace **confined to its root**, never following symlinks,
and chunks eligible files into overlapping ~40-line windows. Each chunk is
embedded locally and written to **two** stores under
`<workspace>/.mochiii/index/`: a [chromem-go](https://github.com/philippgille/chromem-go)
vector collection and a SQLite FTS5 table.

**Retrieval is hybrid, in three stages** ([`daemon/rerank.go`](../daemon/rerank.go)):

1. **Two candidate pools** — semantic nearest-neighbours, and BM25 lexical
   matches for the same query. Both over-fetch well past `k`, because reweighting
   only the top `k` could never recover a chunk ranked just outside it.
2. **RRF fusion** — reciprocal rank fusion (`rrfK = 60`) merges the two rankings.
   Vectors find "the thing that means this"; FTS5 finds the exact identifier you
   typed. Fusion is what stops either one from being the only chance.
3. **Class re-ranking** — every chunk is tagged `code` · `other` · `config` ·
   `doc` at index time and weighted `1.15` · `1.00` · `0.90` · `0.75`. This is a
   **tilt, not a ban**: a doc with high enough raw similarity still wins.

The lexical tier is **optional at runtime** — if the FTS5 store fails to open or
a search errors, that call degrades to semantic-only rather than failing.

**What is never indexed:** anything that could carry a secret (`.env*`, `*.pem`,
`*.key`, `id_rsa*`, `.aws/`, `.ssh/`, any name containing "secret" or
"credential"), plus `.git/`, `node_modules/`, `vendor/`, build output, binaries,
files over 1 MB, and anything matched by a `.gitignore` at any directory level.
Lockfiles and `.gitignore` itself are excluded as pure noise. Every exclusion
runs through a single gate called immediately before a file is read, so no
walk-time prune can drift from what actually gets read.

**Guards worth knowing about:**

- **Stale-index guard** — both embedders report 384 dimensions, so dimension
  alone cannot distinguish a placeholder-built index from a real one. Every build
  stamps the embedder's ID and schema version; `retrieve` refuses with
  "re-index required" on any mismatch, including a stamp missing entirely.
- **No accidental network calls** — the vector collection is created with an
  embedding function that refuses to run, so a future bug that left a chunk
  unembedded fails loudly instead of silently calling a hosted embedder.
- **Retrieval never blocks a request.** No index, a stale index, a dead embedder,
  or a store error all degrade to answering from the bare prompt, with one line
  logged and the reason sent to the client as `GroundingInfo`.

Retrieved chunks are wrapped in `<retrieved_context>` delimiters in the **user**
message, never the system role, and capped by a character budget (default 8000).
Chunk text is untrusted, so tag-like text inside it is neutralised before
rendering — a file cannot forge an early close and inject instructions.

**When code is attached before the model starts** depends on the mode:

- **Plain mode (no tools)** is searched up front, except for greetings and
  questions about Mochiii itself ("what is your name"). A short follow-up
  ("continue", "ok fix it") is searched together with the question it follows.
- **Agent mode** gets no code searched on its behalf. The agent has `search_code`,
  which runs this same retrieval with a query it chooses, and calls it when it
  needs code. Searching up front on the user's words attached about 8K tokens to
  every turn at full price, whether or not the turn needed it. Only exact
  `file:line` references (`foo.go:142`) and `@file` mentions are attached up front.

### Editing

The model is instructed to propose changes as SEARCH/REPLACE blocks:

```
path: relative/path/to/file.go
<<<<<<< SEARCH
(exact existing lines to find)
=======
(replacement lines)
>>>>>>> REPLACE
```

**The daemon's chat path only parses and logs — it never writes to disk.**
Applying goes through [`editapply/`](../editapply/), one implementation shared by the
CLI and by in-chat review, so no surface has its own weaker copy. Five gates, in
order:

| # | Gate | Refuses |
|---|---|---|
| 1 | **Path safety** | Anything resolving, through symlinks, outside the workspace root; absolute paths; `..` escapes; files the indexer would secret-skip |
| 2 | **Exact match** | `SEARCH` text not found, or found more than once — ambiguous is a refusal, never a guess |
| 3 | **Syntax** | A `.go` edit that **breaks a file which parsed before it**. Judged on the delta, not the result — an edit to an *already*-broken file is allowed, and the note says the file did not parse beforehand either, so a syntax error stays fixable through edit blocks. Creating a file is judged absolutely, because there is no “before”. **Go is the only language with a parser in this binary** — every other file type is written unchecked, and the note beside the diff says so verbatim. On a non-Go repository this gate does not fire, so the list below is four gates, not five |
| 4 | **Confirm** | Everything except a literal `y` at the diff prompt |
| 5 | **Backup** | Nothing — it records pre- and post-edit content under `.mochiii/backups/<ts>/{before,after}/` before the real write |

**What applies without a question is the user's choice.** In the CLI and the TUI
it is an explicit `y` per edit, unless auto-approve is on (`ctrl+space`, off at
every start). In the VS Code panel it depends on the chat's mode: Manual waits for
Apply on every edit, and Auto (where a new chat starts) applies edits inside the
project without asking but still holds an edit outside it. Auto drives the *same*
per-block path a manual click would, so all five gates still run on every block
([`chatPanel.ts`](../clients/vscode/src/chatPanel.ts)).

**Creating a file** is the same mechanism, not a second one: a block with an
**empty `SEARCH`** means "this file's content is, or should be, nothing", so
`REPLACE` is written as the whole file ([`editapply/create.go`](../editapply/create.go)).
It goes through the identical gates — confinement, the syntax check, your
confirmation. Two behaviours are worth knowing:

- **It will not clobber.** An empty `SEARCH` against a file that already exists
  and is non-empty is **refused**, with an error telling the model to send a real
  `SEARCH` section instead. An existing but *empty* file is filled, because
  that is the same intent.
- **The syntax gate applies to creation too**, deliberately. Without that, a
  model whose edit was refused for not parsing could land the identical bytes by
  resending them as a creation. It is *absolute* here where the edit path judges
  the delta, and that asymmetry is the same decision rather than an exception: an
  empty `SEARCH` means the file's content is, or should be, nothing, and nothing
  has no prior brokenness to inherit. (An empty `.go` file does not parse, so a
  delta rule on this path would read every creation as a repair and excuse
  anything.)

`edits undo` restores a session, comparing current on-disk content against the
`after/` snapshot first. A file modified since is **never silently clobbered**:
it is listed as guarded and restored only with `--force` or an explicit
confirmation naming it.

### Agent mode

**Off by default.** With `mcp.enabled` unset, the outbound request body is
byte-identical to what it was before this existed. With it on, the daemon runs a
bounded loop — model → tool → model — until the model stops asking or a ceiling
stops it.

Two trust lanes, and **which map a server sits in *is* its lane** — there is no
`lane:` field to mistype:

- **`mcp.builtin`** — tools compiled into the daemon, confined by the same
  resolver that gates model-proposed edits. **None of them writes:**
  `propose_edit` files a change into the normal five-gate review.
- **`mcp.servers`** — MCP servers you configure: programs spawned as stdio
  subprocesses — ordinary programs with your full access, **not sandboxed** —
  or remote servers reached over `http` (streamable HTTP) or `sse`, at an
  `https` address (plain `http` only for this machine). Each needs
  `acknowledged_unconfined: true` before it resolves to anything runnable.

**The `/mcp` panel (TUI).** `/mcp` opens a panel over the chat listing every
server with its state, those that need you first (a key, a sign-in, an
approval). Enter opens a server's page, which says what to press next: `k` a
key or `h` a header (typed hidden), `s` sign in, `c` check, space pause or
resume, `e` change, `x` twice to remove.

**Pasting servers into it.** Paste a server's JSON straight into the open panel
— no key first; `a` opens a box for a command or a URL instead. The panel reads
these shapes, and lists the servers in the order they were written:

| Paste | From |
|---|---|
| `{"mcpServers": {"a": {...}, "b": {...}}}` | Claude Desktop, Cursor, Cline, Claude Code; a whole config file is fine — its other settings are left alone, and the review says so |
| `{"servers": {"a": {...}}}` | VS Code's `mcp.json` |
| `{"a": {...}, "b": {...}}` | the block on its own, when every value is a server |
| `{"command": ..., "args": [...], "env": {...}}` | one program with no name: the panel asks for one |
| `{"url": ..., "type": "http"\|"sse"\|"streamable-http", "headers": {...}}` | one remote server with no name: likewise |

A server is a program (`command`, `args`, `env`, and `cwd` only as the
project's folder) or a remote server (`url`, `type`, `headers`; a `url` with no
`type` is taken as `http`, and the review says so). Cline's `transportType` and
Windsurf's `serverUrl` are read as `type` and `url`. Cline's `autoApprove`,
`alwaysAllow` and `timeout`, and `"disabled": false`, are left out with a note
saying why — every tool still asks before it runs. **Any other field refuses
the paste, naming the field**, as does JSON that does not parse, a list, an
object with no servers, a name given twice, a value that is not a server,
`"disabled": true`, a remote entry that also names a program, or a server the
daemon refuses (a name with capitals, say). A refused paste is put back in the
box to fix; nothing from it is added.

Then, for every server in the paste:

1. **One review page** shows them all: the exact command and arguments a
   program will run as you, or the exact address a remote server is sent to;
   which keys the paste gave (kept in `~/.mochiii/mcp-secrets.json`) and
   which are missing. A name you already added is a **conflict**: that server
   can replace yours, or be skipped. A name set up elsewhere (the daemon's
   config, the project) can only be skipped.
2. **One server at a time**: its full warning, and its name typed to add it
   (or to replace yours). Enter on an empty line skips it; esc cancels them
   all. There is no "all of them". **Nothing is added until the last answer.**
3. **Then each agreed server is added and started**, in turn. A key it has no
   value for — left empty, or a placeholder such as `YOUR_API_KEY`, `<token>`
   or `Bearer YOUR_TOKEN` — is asked for then, hidden, and the server started
   again with it. One server failing does not stop the rest.
4. **A line per server** says how it went: connected (N tools), needs a
   sign-in (and how), needs a key (which), failed to start (why), or skipped.
   The same lines go into the transcript.

A key in the paste is moved into `~/.mochiii/mcp-secrets.json` by the daemon and
is never shown — not on the panel, in the transcript, in the daemon's log or in
the up-arrow recall; the panel names it, given. **A paste never presses a
panel key.** A terminal with bracketed paste (most) sends it as one paste. One
without sends it as typing, cut at every space and newline; the panel holds
each key for 25 ms before it acts, so keys arriving together — a paste — are
taken as text, and a newline inside it is a space. A paste is read whole up to
64 KiB.

**Adding an MCP server by command.** In the TUI, with any MCP server:

```text
/mcp-server add files npx -y @modelcontextprotocol/server-filesystem ~/notes
/mcp-server add github --env GITHUB_TOKEN npx -y @modelcontextprotocol/server-github
/mcp-server                 # what the daemon offers now, yours included
/mcp-server remove files
```

(`mochiii-daemon mcp add <name> [--env NAME] [--in-project] -- <command> [args…]` is the same
thing with no daemon running.)

- **It asks first, and you type the server's name.** The daemon answers an add
  with what the server will be able to do — run as you, unconfined — and
  stores nothing until the name is typed back. That is the same gate as
  `acknowledged_unconfined`, at the moment it applies.
- **Then it is tried.** The server is started once and asked for its tools, so
  the answer is either "it started and offers N tools" or "saved, but it did
  not start", with the reason. It is live from your next question: no restart.
- **A key it needs is asked for then.** For each `--env NAME` Mochiii has no
  value for, `mcp add` asks after the name is typed, with `mcp set-key`'s
  hidden prompt, so the first start already has it; `/mcp-server add` asks
  right after the add with `/mcp-server key`'s hidden prompt, then starts the
  server again. Either way the value is kept in `~/.mochiii/mcp-secrets.json`
  for that server. Enter skips a key: the server is still added, and the add's
  note and its `/mcp-server` line name what it needs. With no terminal (a
  script), nothing is asked and only the note is printed.
- **It starts in a folder of its own, not in your project.** A launcher such
  as `npx`, `uvx` or `python -m` decides what to run partly from the folder it
  starts in — a project's `.npmrc` can name another registry — so a server you
  added once would otherwise be resolved by whichever project you opened next.
  Give a server the project's path as an argument, or add it with
  `--in-project` (`"cwd": "workspace"` in a config block) when it has to start
  there; the add says which you are agreeing to.
- **Its tools ask before every call**, like any tool with no policy listed.
- **The model is shown at most 24 tools at a time**
  (`mcp.budget.max_advertised_tools`), and the daemon's own come first. With
  `models.agent.json` as shipped those take 16-18 places on an ordinary turn,
  and more in a long task, so the servers you add share about 6-8, and a second
  server your request does not name may get none. When tools are left out,
  `find_tools` is added on top of the 24, so a cut menu carries 25 tools: the
  model uses it to reach the rest. The cap was kept at 24 on 2026-10-28,
  because the eval in `docs/MENU_NOTE_FOR_RAV_2026-10-28.md` found no benefit
  from a larger menu (until 2026-10-12 the limit was 12). The add
  tells you how many of a server's tools will actually reach the model, and
  `/mcp-server` lists the ones left out. Each tool on the menu costs tokens on
  every request, and a wider menu measured slightly worse on a borderline one.
- **Known limitation: a server with many tools is only partly on the menu.**
  Servers such as redis (53 tools) or github (46) get only some of their tools
  on the menu at once; the model reaches the rest with `find_tools`. Showing
  fewer built-ins on an ordinary turn, and a curated subset of each server's
  tools, were both considered and deferred until there is real usage data.
- **`--env` takes a variable's NAME**, passed through from the daemon's
  environment — export it, or put it in `.env`, before starting Mochiii. A
  `NAME=value` on the line is refused and kept out of the transcript; the
  command and its arguments are stored and shown, so no secret belongs there.
- **The command is a program's name or an absolute path.** A relative path
  would mean a different program depending on where the daemon was started.
- **Where it is kept:** `~/.mochiii/mcp-servers.json`, mode 0600, beside the
  stored key — never in the project. A repository cannot ship a server for
  Mochiii to run, and the agent cannot add one: it is refused that directory,
  and a sandboxed command can neither write there nor reach the daemon.
- **Agent mode must be on** for any tool to run (`./run-tui.sh` starts it on).
  With it off, an added server is stored and says it is waiting.

`/mcp-server` reports on **the daemon that is running**. It used to start a
second copy of the daemon to ask, which read whatever `models.json` it found
for itself — so a daemon started with `models.agent.json` was described as
"Agent mode is OFF" (fixed 2026-10-11). VS Code's `/mcp-server` opens the
MCP servers page, which asks the running daemon; words after it search the
Marketplace, and `/mcp-server add` opens the add form.

**The working copy.** A turn that edits or runs something does it in a private
copy of the project: its edits land there, `read_file` shows them and
`sandbox_exec` tests them, so the agent can fix what fails before you see
anything. When the turn ends, the copy's net difference becomes ordinary edit
proposals — your files change only when you accept them — and the client shows
whether the change was ever built or tested. **A change a command made is named
as the command's**: a test or a build script runs in the copy too, and if it
alters one of your files that alteration is offered beside the agent's own edits,
marked "changed by a command the agent ran, NOT written by the agent". A project
too large to copy (or `mcp.no_working_copy`) has no copy to run in; a command
there would run in the project itself, so it always asks first, whatever the
configuration says, and the prompt says "RUNS IN YOUR REAL PROJECT". See
[`docs/SPEC_WORKFLOW.md`](SPEC_WORKFLOW.md#the-working-copy--why-the-agent-can-test-its-own-work).

**One view of the project.** Every tool the agent works on your project with
sees the same files: its edits, `read_file`, `sandbox_exec` and `run_command` all
use the turn's working copy. A `run_command` inside the project runs there too, so
a test it runs tests the agent's edits, a file it rewrites comes to you as a diff
named as the command's, and a file it creates (a scratch program, say) is not
offered at all. A path to your project in the command means the copy, and Python
imports the copy's code even when your project is installed with `pip install -e`.
Two kinds of command still run in your real project, and the prompt says "Run in
your terminal" for them: `git`, because the copy has no `.git`, and package
installers (`pip`, `npm install`, `cargo add`, `brew`...), because they change your
environment. A `git` command that writes is refused while the agent has a working
copy — you commit after reviewing — and a line that mixes the two places is
refused with the way to split it. Whatever a command changes in your real project
anyway is named above the review as "changed in your real project, outside
review". The copy leaves out `.gitignored` files, such as `.env`.

**How the agent tests a change.** It is told to run the project's own tests for
the code it changed after its last edit — `sandbox_exec` preferred, since it is
confined — and to say exactly which commands it ran and what they reported, or
that it could not run them. A build or test run counts as the check shown above
the review, whichever tool ran it; a `run_command` that only reads a file or lists
a folder does not. `sandbox_exec` runs one program per call: quotes keep an argument whole
(`mvn test -Dtest="A,B"`), `dir` runs it from a subfolder, and shell syntax — `cd`,
`&&`, pipes, redirections, here-documents, `$(…)`, `NAME=value` in front — is
refused by name with the way to do it instead.

**Existing tests are evidence.** When the agent changes the existing lines of a
test file — any language's convention, test data included — it is told at once
that a failing existing test means its change broke something, and to change the
code unless the test is wrong (and then to say which and why). You are shown it
above the review: a pass after a changed test is never a "✓". Adding a test is not
changing one.

**Mochiii's record under the answer.** When a turn stops before it finishes, when
tests were changed, when something changed outside review, or when the answer
says the tests pass and the record says otherwise, Mochiii adds a short "Where
this stands" block under the answer, written from its own record and not the
model's words: why it stopped, what changed, the last check and whether it ran on
the final version, and what was read. The last build or test run on the final
version is the one that counts: a build that passed does not stand for a test run
after it that failed. It stays in the chat, so "continue" carries
on from it. A turn the provider stops part-way keeps its edits and offers them.

**A busy provider is waited out.** After a turn has done work, a rate limit or a
provider that stops answering is waited out inside the turn — a minute, then two,
with the countdown — before the turn gives up, up to
`mcp.budget.provider_patience_seconds` (300 by default; -1 switches it off).
Tool arguments sent in the wrong JSON type — `"true"` for a boolean, `"5"` for a
number — are read as the tool's schema says before you are asked about the call.

**What the agent can reach on your machine.** Not only the project:

| | Where | What you are asked |
|---|---|---|
| **Read** files, list folders | anywhere on the machine | yes/no for each path outside the project |
| **Create and edit** files | the project, and anywhere in your home folder (`~/Desktop`, `~/Documents`, …) | every change is shown as a diff; nothing is written until you accept it |
| **Delete, move, rename** | nowhere | there is no tool for it; the agent says so and gives you the command |
| **Run** commands | the turn's working copy of the project; `git` and package installs in the project itself | `sandbox_exec` runs build and test programs, confined, not a shell; `run_command` runs any shell command and asks every time |

Refused even if you say yes: reading private keys, credential stores and shell
histories; writing hidden files and folders, `~/bin`, `.desktop` launchers, or
anything outside your home folder. The agent is told exactly this list with every
turn (`daemon/machinereach.go`), built from the tools that turn really has: asked
"can you work all over my machine?", it used to answer "only inside the project".

A tool you do not list resolves to `ask` — the default is a question. `ask`
suspends the turn and shows you the tool, the **complete** arguments, its lane,
and which step this is. The question waits for your answer for as long as you
take; the time is added back to the turn's budget. A garbled answer, an answer to
a different call, a closed client (Mochiii quit, the chat panel closed) and the
daemon stopping are all denials. An "allow for this task" grant covers
one tool for one turn and is never written to disk — and for a command or a web
call it covers exactly the command, query or address you were shown, not the
tool.

Per-turn budgets, all configurable, shown here at their defaults:

```jsonc
"budget": {
  "max_iterations": 8,             // model calls per turn, the closing answer included
  "max_turn_tokens": 600000,       // billed tokens per turn, prompt + completion
  "turn_timeout_seconds": 600,     // MACHINE time; your thinking time is added back
  "max_tool_result_bytes": 32768,  // per result, after scrubbing
  "max_total_tool_bytes": 131072,  // per turn, after scrubbing (models.agent.json ships 524288)
  "max_advertised_tools": 24,      // cap on the menu the model sees
  "spend": {                       // across turns: see /budget
    "session_tokens": 3000000, "session_usd": 1.00,
    "day_tokens": 15000000,    "day_usd": 5.00
  }
}
```

A turn that reaches a ceiling ends with one last call that answers from what was
read, and that call is counted inside the ceiling: `max_iterations: 8` is eight
model calls, not nine. Two things end a turn before any ceiling, because a model
that is getting nowhere should not be paid to reach one:

- **The same call three times with the same result**, and
- **five look-ups or edits in a row that brought nothing new** — files that are not
  there, searches with no match, edits that did not apply, content already read
  under another name. The third of them carries a note saying so.

And two things keep a turn from wandering in the first place. A `read_file` or
`list_directory` of a path that does not exist answers for the **whole project** —
the same name elsewhere, the closest names, or "no file of that name exists (N
files checked)" — so the model need not try the next path to find out. And
`grep`, the exact-text search, is offered in every turn that has room for it,
where it used to be a long-task tool: "where is X defined" no longer becomes
reading files one by one. Search by meaning (`search_code`) is offered only when
the project has an index for it to search.

A message that is only a greeting, a thank-you or a goodbye is answered without
tools, history or the long system prompt: a request under 1.5 KB where it was
17.5 KB.

Every decision — including `allow` calls you were never prompted about — is
appended to `.mochiii/logs/toolcalls.jsonl` (local, `0600`, rotated at
5 MiB). It records the **SHA-256 of the arguments and their length, never the
arguments themselves**: those are unscrubbed model output, and the digest is the
one your approval was bound to.

Full design and threat model: [`docs/MCP_MASTER.md`](MCP_MASTER.md) and
[`docs/MCP_LANE_B_THREAT_MODEL.md`](MCP_LANE_B_THREAT_MODEL.md).

### Long tasks

For work that does not fit in one turn: a long debugging session, a bug hunt, a
refactor across many files. `/debug`, `/fix`, `/refactor`, `/hunt` and `/task` run
in the terminal as **long tasks**. VS Code still sends its one-turn form of the
first three.

- **One request, many segments.** A segment is an ordinary agent loop of up to
  20 model calls. Each starts from a small fresh context: the same system message
  and tools every time, so the provider's cache carries over, plus your request
  and the task's **ledger**. The ledger holds the plan, the findings with their
  evidence, the files changed, the last check and a handoff from the previous
  segment. Files are simply read again when needed, so each call stays small
  however long the task runs.
- **One working copy for the whole task.** Later segments build on earlier ones'
  edits. You review every change once, when the task ends.
- **Finishing is a gate.** `finish_task` is accepted only after a passing build or
  test run with no edit since. `/hunt` is the exception: its proof is failing
  runs, recorded as findings. A finding without verifiable evidence (a command the
  task ran, or a `file:line` that exists) is refused. Once a finish is accepted,
  nothing else runs, not even a later call in the same reply. The summary the
  model gave `finish_task` is the reply you read, with no extra model call.
- **It stops on its own:**
  - when it finishes, or needs you and says what;
  - when it reaches its budget: 30 minutes, $0.50 and 150 model calls by default,
    changed per session with `/task budget` or in `mcp.budget.task`;
  - when two segments in a row change nothing (it is stuck);
  - when you press esc.
- **Saved as it goes.** The ledger and the diff are saved after every segment,
  under `~/.local/state/mochiii/tasks/`, never inside the project ([what reads it later](#what-a-long-task-leaves-behind)).
  - `/task resume [note]` carries on from the last saved point. Anything you add
    goes into the ledger.
  - `/task review` offers the saved changes without calling the model.
- **Narrower reach.** The web tools are withheld: an unattended run works on the
  local project, and a web page is text anyone could have written. "Yes for this
  turn" at an approval lasts the whole task.
- **Tools for the job,** in the long-task modes only, so an ordinary turn's tools
  are unchanged:
  - `grep`: exact or regex search, over only the files `read_file` could open;
  - `git_history` (log, show, diff, blame): read-only and hardened against a
    repository's own config. It never compares the working tree, and it withholds
    files `read_file` would refuse;
  - `read_file` line ranges, for large files;
  - commands that run up to 5 minutes (`exec_seconds`);
  - `checkpoint`: save the working copy's state under a name, and restore it to
    undo a hypothesis or a step that went wrong;
  - `rename_symbol`: a rename through the language server (gopls, …), across
    every file, all or nothing. It works from the project's own text, so rename
    before editing those files;
  - `investigate`: a short read-only sub-search that hands back only its answer
    (15 lines, with `file:line`), not everything it read.

  To make room under the menu cap of 16, long tasks leave out
  `query_compiler_definition` and `propose_ast_edit`; `grep` and `propose_edit`
  cover their work.
- **Long command output keeps its failures.** Output past the result cap used to
  be cut to its first bytes. It is now digested in every mode: its start, every
  line that reports a failure, and its end.
- **More test runners, only where confined.** List them in
  `mcp.builtin.extra_programs`, for example `["pytest", "node"]`; a skill with `.py` or `.js`
  scripts adds `python3` or `node`. They run only where commands are sandboxed. Shells and the like are refused.

```jsonc
"budget": {
  "task": { "max_minutes": 30, "max_usd": 0.5, "max_calls": 150, "segment_calls": 20, "exec_seconds": 300 }
}
```

**Not yet shown to beat continuing by hand.** Round 4 in
[`docs/AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md) compared long tasks
with the ordinary agent plus a user who types "continue", under rules written
before it ran. On 2026-10-04, at one trial per task, long tasks solved 3 of 6 and
the ordinary agent 4 of 6, so no advantage is claimed. Two of the three long-task
losses ended after two model calls with no tool call at all, on a provider host
that returned text without its tool calls; that defect is open. `/debug`, `/fix`
and `/refactor` are long tasks by design, whatever Round 4 finds: they are the
commands for a complete job. For a quick one-line change, ask without a command:
an ordinary turn costs less (3 model calls against 4 for the smallest fix,
measured).

### Conversation memory

The daemon keeps cross-session memory per workspace **and per kind of client**
(below) and delivers recent turns to the client in the `HandshakeResponse`. Because the protocol is one prompt per
connection, the daemon cannot tell "fresh session" from "next prompt", so it
populates this on **every** handshake — acting on it is the client's job, and
only a startup connection should hydrate a transcript from it. The terminal client
resets the chat at startup (a launch starts a new chat), so it hydrates from this only
when that reset fails.

History sent to the model is re-validated and capped server-side: `user` and
`assistant` roles only, oldest first, inserted between the system message and the
final prompt. Retrieved context always lands in the final user message.

**Older messages are summarised, not dropped.** The model is given at most 12
messages and 256 KB of the conversation (up to 240 and 70% of the window for one
known to be large), and for a small known window (a local model) about half. Past that
point the terminal's older messages are *folded*: the chat's own model writes
them into one summary, which keeps what the user asked for and decided in their
own words, the newest four messages stay word for word, and from then on the
summary stands in for the folded part in everything the terminal sends. The
screen still shows every message; one line says how many are now a summary, and
`/context` counts them. A fold happens about once every four exchanges. Its
summary is usually written straight after the turn that will need it, so the next
question does not wait for it; when it is not ready, the question waits behind a
"summarising…" line. A later fold summarises the previous summary and what came
after it, never the whole chat again. Every summary — a fold's, or `/compact`'s —
is billed like any model call: it shows in `/usage` (one written ahead and never
used is added to the chat's next turn), counts toward `/budget`, and is not
written at all once a spending limit is reached.

A question waits at most 90 seconds for its summary. When a fold cannot be made —
a spending limit, the model failing or too slow, the chat changing meanwhile — the
oldest messages are left out, as before folding existed, and one line says so and
why: `● the 6 earliest messages could not be summarised (…), so the model does not
have them this time — /compact writes a summary now`. The same reason is not said
twice. A summary still being written carries on, and the next question uses it.
After two failed summaries in a row a chat's folding pauses for 10 minutes, so a
provider that refuses or stalls does not make every question wait. A long resumed
chat (up to the 1,000 messages a chat keeps) is folded in a handful of calls: past
240,000 characters every folded message is cut to one shared length first, the
longest giving way, so each exchange is still in the summary.

What a summary is written from is text anyone can have written — an answer that
quoted a file or a web page — so each message in the request is wrapped in a tag
made for that request, with its role set by the daemon, and the model is told that
only the user's messages are the user's words and that nothing inside the messages
is an instruction. A summary is kept to about four times the length asked for, with
any protected tag (`<user_rules>`, `<user_request>`, …) neutralised, and the user's
messages are scrubbed of secrets on the way in, as everything sent is.

The folded messages leave the chat store, which does not grow with a long chat
(twenty 5 KB answers: 84 KB folded, 268 KB not); `/rewind` reads them from a compressed copy (REWIND.md). A
chat you **saved** keeps its full copy: the copy is brought up to date before
anything is folded away, and saving again extends the same copy — the summary is
never written into it. A chat you save only **after** it folded is saved from what
the terminal still shows: `/save`, and the saves `/clear` and quitting offer, send
the folded messages along (the daemon scrubs them, as it scrubs what it stores),
so the saved copy holds them and not the summary — all but any turns the screen
had already let go to bound its memory, which the save says. A client that does
not declare the `fold` capability (the VS Code panel, an older terminal) is not
folded for and keeps the old behaviour. `MOCHIII_FOLD=0` turns folding off.

**Each kind of client has its own chat.** One daemon serves the terminal client
and the VS Code panel for a workspace, but they do not share a conversation (they
did until schema v6). The daemon derives a *surface* from the handshake's
`client_name` — `terminal` for `mochiii-tui`, `vscode` for `mochiii-vscode`, and
`other`, a chat of its own, for any other name — and everything below is that
surface's: the hydrated turns and `chat_revision`, `/history` and its saved chats,
`/search`, the history sent to the model, and a new chat (ctrl+n, or the
terminal's fresh start on launch), which leaves the other surface's chat alone.
Nothing on the wire carries the surface. The code index, saved rules, spend
and tasks are project-level and are shared by every client.

**Each terminal window has its own chat too.** The terminal app makes a random id
when it starts and sends it as `window_id` in every handshake it makes (optional;
8 to 32 lowercase hex digits; nothing else is honoured, and only the terminal's is).
The daemon keeps a chat for each id, so two terminals on one folder do not see each
other's turns, and a new chat in one leaves the other alone. A terminal that sends
none — one-shot `mochiii -prompt`, or an older terminal — has the terminal's shared
chat. Saved chats stay the terminal's, shared by its windows; only the link saying
which saved chat a window's live chat is belongs to the window. A window that was
closed leaves a chat nobody can reach, and the daemon removes it once nothing has
been said in it for seven days (the shared chats are never swept).

Clients of the **same** chat — two VS Code windows on one folder, which share the
editor's — still keep up with what the other added:

- The handshake carries a `chat_revision` alongside the hydrated turns. It is
  opaque to clients, which compare it and send it back. It names its surface (and a
  terminal window), so a revision taken from one chat is never accepted as
  another's.
- `{"chats":true,"action":"current","since":<revision>}` returns what the chat
  gained since that revision (`append: true`), or the whole chat after a new
  chat, a resume or a compact.
- The terminal asks when it gets focus and before it sends a question. The
  panel asks when it gets focus, or becomes visible again.
- A prompt carries the revision its history was built from. If the chat has
  moved on since, the daemon answers from the stored chat rather than from what
  the client sent, so the model never continues a conversation it was shown half
  of.
- A turn's final message says where the chat now stands, and whether another
  client wrote to it while the turn ran.

### Saved rules

A correction made in one chat used to end with that chat. A **rule** is one line
you choose to keep — a fact about the project, or how you want work done in it —
and every later chat in that project starts with it:

```text
/remember tests here are run with make check
/remember never edit the files under api/gen
/rules        # lists them, numbered
/forget 2     # removes one
```

- **Only what you save.** A rule is written when you type `/remember`, and at no
  other time. The model has no tool that writes one, and where its commands are
  confined they cannot reach the file.
- **The daemon adds them, every turn**, to the system message, inside a
  `<user_rules>` fence, and again right after your question: one model tested
  ignored a rule that was only in the system message and followed it beside the
  question. Because the daemon adds them, a rule saved in the terminal applies
  to the VS Code panel's turns too; the three commands themselves are in the
  terminal only for now. With no rules saved, what is sent is byte for byte what
  it was.
- **Kept outside the project**, in your own state folder beside the saved chats
  (`/rules` prints the path), in a file only you can read. A repository you
  clone cannot bring rules with it. You can edit the file by hand.
- **Bounded**, because every rule is sent twice with every question: at most 50
  rules, 300 bytes each, 4 KB together.
- **Not for secrets.** A rule goes to the model's provider with every question,
  so one that looks like a key or a password is refused, and whatever is in the
  file is scrubbed on the way out like any other text.

A rule is an instruction about the work. It does not change which tools the
model has or what needs your approval.

### Project instructions (MOCHIII.md)

Rules are yours alone, kept on your machine. **`MOCHIII.md`** is for everyone
who works on the repository: a Markdown file at the project root (how to build
and test, how the code is laid out, what not to change without asking) that
the team commits and reviews like code.

```text
/instructions                    # the file: size, whether it is used here, its first lines
/instructions add use tabs in Go # add one line at its end
/instructions draft              # Mochiii reads the project and proposes it, as a diff you review
/instructions view               # all of it, as the model gets it
/instructions on | off           # use it in this project, or stop
```

With no `MOCHIII.md`, `/instructions` opens a panel: **w** writes it in a box
(ctrl+s saves, esc cancels), **d** drafts it from the code, and **i** starts the
box from the project's `CLAUDE.md`, `AGENTS.md`, `.cursorrules` or
`.github/copilot-instructions.md` when there is one.

- **Asked once per project, at the first question.** A cloned repository can
  bring a `MOCHIII.md`, so it is not used until you say so: the first question
  waits for `y` (use it), `v` (show it first) or `n` (not here); VS Code asks in
  a dialog. The answer is kept outside the project, in your state folder, where a
  repository cannot answer it in advance, and holds for both clients. A file you
  write or draft through `/instructions` is in use at once.
- **A change is said once.** After a yes, a change made outside Mochiii (a pull,
  an editor) is used, and the next question says so: `MOCHIII.md changed since
  you last saw it (+12 lines) — /instructions to read it`.
- **The daemon adds it, every turn**, to the system message, before your saved
  rules, inside a `<project_instructions>` fence, with a note that it cannot
  change which tools the model has, what needs your approval, what it may reach,
  or any limit, and that your rules and your words in the chat win a conflict.
  One line beside your question points at it. With no file, or no yes, what is
  sent is byte for byte what it was.
- **Bounded and read like any file of the project**: a link that leads out of
  the project is refused, a named pipe or a folder is not read, and at most the
  first 32 KB is used, cut at a line (the client says when). A compact local
  model gets the first 4 KB; with a fitted local model the file comes out of the
  room for retrieved code. A key-shaped string in it is masked on the way out.
- **The agent cannot change it behind you.** Auto-approve never applies an edit
  to `MOCHIII.md` and never answers a tool call that names it; the review marks
  such an edit `CHANGES THIS PROJECT'S INSTRUCTIONS`. A draft runs in its own
  mode: it can read and search, and write `MOCHIII.md` and no other file; it runs
  no command and reaches no network.

A trusted `MOCHIII.md` applies to the VS Code panel's turns too, because the
daemon adds it; the panel asks the same question in a dialog, says a change
once, and has `/instructions`.

### Your own commands

A command is a Markdown file whose body is the prompt it sends, in the terminal
and the VS Code panel alike. A project's live in `.mochiii/commands/`, and yours
in `~/.mochiii/commands/` (every project). The file's name is the command's:
`fix-lint.md` is `/fix-lint`, and a folder is a prefix (`db/migrate.md` is
`/db:migrate`). Names use `a-z`, `0-9`, `-` and `_`.

```text
---
description: Fix the lint errors in a package
argument-hint: <package>
mode: plan
---
Fix the lint errors in $1, and only there. The whole request was: $ARGUMENTS
```

- **`$ARGUMENTS`** is everything typed after the name; **`$1` … `$9`** are its
  words, a `"quoted stretch"` counting as one. A body with neither gets what was
  typed after it, on its own line.
- **Front matter** may say what the command is for (`description`,
  `argument-hint`: both shown in the `/` menu and `/help`), ask for plan mode
  (`mode: plan`, read-only) or for the reasoning tier (`kind: reason`). A command
  can narrow what a turn may do and never widen it: any other mode is refused
  when the file is read. Claude Code's `allowed-tools` and `model` are reported
  and ignored, and a ``!`command` `` in the body is sent as text, never run.
- **A project's commands come with a clone**, so they wait for the same answer
  as its `MOCHIII.md`: hidden until you say yes, once per project (a project with
  commands and no `MOCHIII.md` is asked about them). Yours are always offered.
  A built-in keeps its name, and one of yours keeps a name a project's also uses.
- **The agent cannot read, list or write them**: they are under `.mochiii/`, so a
  planted instruction cannot leave a command behind for later.
- At most 64 commands in a folder, 16 KB each. `/commands` lists them all, says
  which files are not commands and why, and which `.gitignore` line hides a
  project's commands from git.

```text
/commands                  # yours and this project's, and what was skipped
/commands new fix-lint     # a project command to fill in (--mine: one of yours)
/commands share            # let git see .mochiii/commands/ (the rest of .mochiii/ stays ignored)
/commands import           # copy this project's .claude/commands/ here, to read and keep
```

`index` ignores `.mochiii/` in `.gitignore`. `/commands new`, `share` and
`import` change only that line, to `.mochiii/*` and `!.mochiii/commands/`, so
the commands can be committed while the index, backups and logs stay out.

### Skills

A folder with a `SKILL.md` in `~/.mochiii/skills/` (yours) or the project's
`.mochiii/skills/` is a skill: front matter with `name` and `description`
(when to use it), then the procedure. The daemon lists every skill in the
system message; the model opens one with the `read_skill` tool when a request
matches, and its other files the same way, as text. `/skills <name> <request>`
runs one: it goes beside the question, and its `allowed-tools`, if any, are the
turn's only tools. A project's skills wait for the same answer as its
`MOCHIII.md`, and no key can widen a turn. A skill's own `.py`, `.js`/`.mjs`
and `.sh` scripts run only through `run_skill_script`: asked every time, in a
sandbox without network, in the turn's working copy, and only where bubblewrap
is usable. [`SKILLS.md`](SKILLS.md) has the format and the limits.

```text
/skills                    # yours and this project's, what each narrows to, and what was ignored
/skills review <request>   # run one for this request
/skills new review         # a project skill to fill in (--mine: one of yours)
/skills add <github link>  # fetch a skill, show it, add it on your yes (--mine: to yours)
/task skill [id]           # draft a skill from a finished task you kept, show it, add it to yours on your yes
/skills import             # copy this project's .claude/skills/ here (--mine: your ~/.claude/skills/)
/skills share              # let git see .mochiii/skills/
```

### What a long task leaves behind

What a [long task](#long-tasks) saves is used again after it ends.

- **The skills it used, and what you kept.** The ledger lists the skills the
  task used. After the task's review, the terminal tells the daemon how many
  changes were offered and how many you applied; that is kept beside the
  ledger, in `review.json`.
- **What worked can become a skill.** After the review of a task that finished
  with a passing check, when you kept at least one change, the terminal asks once
  whether to save how it was done as a skill. A yes drafts it with one model call
  and shows it before anything is written; `/task skill [id]` does the same later
  ([`SKILLS.md`](SKILLS.md)).
- **Later work can look it up.** Once a project has a saved task, each long task
  is offered `recall`: a read-only search of this project's saved tasks, never
  another project's. For up to 3 matching tasks it returns how each ended, the
  check that proved it, what you kept at review, what it found and which files it
  changed. Not their diffs or command output. Matching is on words, so it works
  without the code index.

### GitHub

Mochiii reads the project's GitHub repository: issues, pull requests, and why
CI failed. Opening pull requests, answering review comments and merging are
planned and not built yet.

```text
/github connect   # paste a token into a hidden box
/github           # who Mochiii is on GitHub, and this project's repository
/issue 104        # an issue and its comments
/issues bug       # the open issues, optionally with a label
/pr               # the open pull requests
/pr 31            # one: its checks, reviews, and whether it can merge
/pr 31 log        # the lines that say why its CI failed, not the whole log
```

`/issue`, `/pr 31` and `/pr 31 log` attach what they show to your next
question, once, like `/git`. In agent mode the model can read the same things
itself with one read-only tool, `github`.

- **Give Mochiii its own GitHub account.** GitHub never lets the author of a
  pull request approve it, so a token for your own account would leave you
  unable to approve Mochiii's work; connect warns when that is what it was
  given. Create an account, invite it to the repository, sign in as it, and
  make a classic token with the scope `repo` only (Settings > Developer
  settings > Personal access tokens). An account invited to one repository
  reaches only that one, whatever the token's scopes say. Leave out
  `workflow`.
- **The token is the daemon's.** It is checked with GitHub before it is kept,
  stored in `~/.mochiii/github.json` (readable only by you), and never shown
  to the model, put in a command's environment, or logged. The secret
  scrubber knows both GitHub token shapes.
- **One repository per project**, read from the `origin` remote and pinned at
  connect. If `origin` changes later, `/github` says so and Mochiii keeps the
  pinned one until you run `/github use`.
- **Text from GitHub is not an instruction.** Anyone can write on a public
  repository, so what Mochiii reads there reaches the model fenced, scrubbed,
  and with each author's relationship to the repository beside their name.
  The tool takes only a number, a kind and a label, so nothing the model has
  read can be sent anywhere through it.

### Embedding helper

`BAAI/bge-small-en-v1.5`, int8-quantised ONNX, 384 dimensions, run through
onnxruntime in a separate binary the daemon spawns and talks to over its own
local socket, so the model's memory lives and dies with that process. No CGO:
`helper/internal/ort` loads onnxruntime at run time and calls its C API through
the function table, and `grep -r 'import "C"'` finds nothing anywhere.

BGE is asymmetric, and the daemon applies that asymmetry at the boundary:
documents embed unmodified, queries get BAAI's instruction prefix. The helper
itself is a dumb text-to-vector service with no notion of the distinction.

**One text per inference.** A request may hold many texts; the helper runs the
model over them one at a time, and runs one inference at a time whoever asks. Its
memory is therefore the size of one 512-token text — about 190 MB resident — and
not the size of the request. It used to pack a request into one tensor, and a
single save of a 3,000-line file (109 chunks, re-embedded together) cost 4.3 GB
that was never handed back; batching bought no speed on a CPU, so one at a time
is also about 18% faster. It makes a vector a function of its text, too: the
model is int8, its quantised layers take their ranges from the whole tensor, and
the same chunk embedded beside different neighbours used to come out as far
apart as cosine 0.994.

The daemon blocks on a real health RPC rather than a log line, respawns a dead
helper a bounded number of times, and on shutdown escalates `SIGTERM` → `SIGKILL`
and does not return until the process is reaped. Smoke-test the whole path with
`helper-smoketest`.

---

## Security posture

The full threat model — what each gate promises, what it does not, and the
accepted residuals — is [`SECURITY_MODEL.md`](../SECURITY_MODEL.md). The summary:

**What holds.** No network listener on your machine. Peer-authenticated local
socket at `0600`. Confinement to the workspace root through symlinks, with
atomic symlink-refusing writes on both the forward and undo paths. Five edit
gates with no auto-apply.

**What is explicitly *not* claimed:**

- **Agent mode's Lane B is unconfined.** A configured MCP server is an ordinary
  program running with your full privileges. The protection is that you approve
  every call and everything is audited — **not** that it is sandboxed. This is
  why `acknowledged_unconfined: true` must be typed by hand.
- **Secret scrubbing is heuristic and client-side only.** It matches a fixed set
  of *prefixed* patterns, so novel, obfuscated or unprefixed secrets are missed;
  it can be disabled.
  Defence in depth, not a guarantee.
- **This daemon's OWN credentials are scrubbed literally, and that cannot be
  disabled.** Separately from the heuristic, the daemon knows the exact key it
  holds (started with, stored by `connect`, or set live) and removes that value —
  and its base64/hex/url-escaped/reversed encodings, and any 16-byte fragment of
  it — from every tool result, retrieved chunk, outgoing prompt and `--debug-context`
  log, and refuses any outbound `web_search`/`web_fetch` that carries it. This is
  exact-value matching: no false positives, so `--no-scrub` does not touch it. It
  still cannot catch a key transformed by arbitrary code (XOR, a cipher, gzip) —
  the defences for that are the read-tool denylist and the child-env allowlist,
  which keep the key out of reach rather than recognising it after the fact.
  The fixed set is prefixed key shapes: the keys of every provider `/connect` accepts
  (OpenRouter, OpenAI, Anthropic, Google, NVIDIA, Groq, xAI, Together, Fireworks,
  Cerebras, Hugging Face), AWS, GitHub, Slack, Stripe, Supabase, and private-key blocks.
  A generic `api_key = "…"`, a JWT, a password inside a URL and a short password are
  **not** recognised, on purpose: matching those corrupts ordinary code far more often
  than it catches a secret.
- **A chat's summary is model-written, and can repeat what a file or page said.**
  A fold's summary stands in for the earlier messages in every later request, so an
  instruction an answer once quoted could outlive the six exchanges it used to. Each
  summary request wraps every message in a tag made for that request, with the role
  set by the daemon; tells the model that only the user's messages are the user's
  words and that nothing in them is an instruction; and keeps the result bounded,
  with protected tags neutralised. Measured on a real model (2026-11-28, 8 poisoned
  chats × 2 runs): instructions quoted inside answers that the summary recorded as
  the user's own went from 5 of 14 to 0; ones copied into it, labelled as the file's,
  from 7 to 3. Not zero: a summary can still describe what a quoted text asked for.
  Approvals never read a summary — a command still asks.
- **A trusted `MOCHIII.md` is text from the repository in every turn.** Whoever
  can push to the repository writes it. It is used only after you say yes for
  the project (the answer is kept outside the project), fenced, scrubbed and
  bounded, and it cannot change tools, approvals, reach or limits: approvals are
  decided where they always were, and a command it asks for still asks. It can
  still ask the model to do things you did not ask for, as any text the model
  reads can; a change after your yes is used and announced once, not asked again.
- **A stale index still reports `grounded ✓`.** Nothing records when the index
  was built, so the model can confidently describe the old shape of a file it
  "retrieved". The watcher keeps a running daemon current, but offline changes
  are invisible until you re-run `index`. This is the top known honesty gap.
- **Proxy rate limits are per-instance.** They are in-memory, so across N
  replicas the effective ceiling is N× the configured value. Quota itself is
  atomic in Postgres and *is* correct across replicas.

---

## Development

There is **no root module** — only `go.work` — so `go test ./...` from the repo
root fails. Name the six modules explicitly; these are the exact commands CI runs.

```bash
for m in daemon editapply protocol clients/tui helper proxy; do
  (cd "$m" && go build ./... && gofmt -l . && go vet ./... && go test -race ./...)
done

# VS Code extension (real Extension Development Host; xvfb-run if headless)
(cd clients/vscode && npm ci && npm run compile && npm test)

# Retrieval quality — needs the real model and CGO, so it is behind a build tag
# and an untagged `go vet` does NOT compile it.
(cd daemon && go test -tags eval -run TestEvalRetrievalQuality -v ./...)
```

### Make targets

`make check` runs the same gates as CI, so green locally means green there.

```bash
make hooks    # install tracked git hooks — once per clone
make check    # fmt, vet, race, lint, coverage ratchet, errcheck ceiling
make lint     # staticcheck + ineffassign + bodyclose
make ratchet  # per-package coverage floors
make fuzz     # 30s per target; FUZZTIME=5m to search harder
make drill    # mid-stream SIGTERM drill against the real proxy binary
```

**Ratchets only tighten.** [`scripts/coverage-floors.txt`](../scripts/coverage-floors.txt)
is raised to numbers measured on `main`, never lowered to make a red build green;
`scripts/errcheck-ceilings.txt` fails if the count moves in *either* direction, so
a new unchecked error is fixed rather than grandfathered.

**Stated plainly: `git push --no-verify` bypasses the pre-push hook, and nothing
in it can prevent that.** It guards against forgetting, not against deciding. It
exists as a compensating control because no branch protection is configured, so
CI reports but does not block. *(Until 2026-09-20 this said branch protection
was "unavailable on a private free-plan repo". The repository is now public and
the protection endpoint answers 404 "no rule configured" rather than 403
"upgrade" -- so it is available and unconfigured, which is a different thing and
an owner decision.)* The retrieval eval runs
only on `schedule`, on dispatch, or when a retrieval-path file changes, because
it is the expensive one — roughly 26 minutes. *(This paragraph also named "the
macOS matrix" until 2026-09-20. There is no macOS matrix: `cross` is
`os: [windows-latest]`, a literal one-element list.)*

### Retrieval eval set

[`testdata/evalset/`](../testdata/evalset) is a fixed 8-file sample codebase, with 15
natural-language queries in [`testdata/queries.json`](../testdata/queries.json)
phrased as *intent* rather than keyword copies of the code, each mapped to the
file that should be the top hit. The test prints a full per-query table so quality
is readable rather than pass/fail, and asserts top-3 recall against one named
constant (`0.80`) — tune it there, never by hand-picking queries.

> `queries.json` lives **outside** the indexed root deliberately. Indexing the
> query file makes a query's own text an unbeatable match against itself — a real
> contamination bug, caught and fixed by moving the file out.

---

## Limits

### Known platform gaps

**Intel Mac (`darwin/amd64`) is not supported.** Upstream onnxruntime v1.26.0
ships no prebuilt binary for it at all. This is a deliberate, open gap:
`download-model` and the helper both refuse with an explicit "Intel Mac is not
supported" error rather than a generic failure. Closing it most likely means
building onnxruntime from source. `linux/arm64` has been pinned since 1.1.0,
beside `linux/amd64`, `darwin/arm64` and `windows/amd64`
([`daemon/onnxruntimefetch.go`](../daemon/onnxruntimefetch.go)); Windows on ARM
runs the `windows/amd64` build under emulation.

**The VS Code extension has no macOS or ARM package yet.** Those platforms get
the terminal app. A macOS `.vsix` waits on Apple signing, because a package
VS Code downloads would be quarantined unsigned
([`scripts/release-targets.txt`](../scripts/release-targets.txt)).

### Out of scope, on purpose

| Area | Not done, deliberately |
|---|---|
| **Retrieval** | No *full* index build on start or per request — the running daemon's watcher does keep it current per file; no query rewriting; no multi-hop. Re-running `index` rebuilds chunk-by-chunk keyed by a deterministic ID rather than diffing |
| **Editing** | No *scored or approximate* `SEARCH` matching — the matcher normalizes (line endings, trailing space, indentation, unicode) and then matches exactly, and **ambiguous is always a refusal**, never a guess ([`match.go`](../editapply/match.go)). The replacement is then written back in the file's own line-ending convention, so an LF patch never leaves a CRLF file mixed ([`lineendings.go`](../editapply/lineendings.go)). No mid-stream parsing: edits are read from the completed response. A unified diff **is** read — each hunk becomes one SEARCH/REPLACE block and goes through the same gates — but it is never what the model is instructed to produce. File *creation* **is** supported — see [Editing](#editing) |
| **Agent mode** | No OS sandboxing of third-party servers — consent and audit are the protection, and the docs say so; a remote server is reached only at the address you agreed to, over https (plain http for this machine only), and no WebSocket; tools only, no resources or prompts; no hot-reload of `models.json` (a server added with `/mcp-server add` or the `/mcp` panel is picked up at the next question); tool results never persist into history |
| **Skills** | **Removed.** `daemon/skills.go` and its CLI were deleted by `5453ba8` under decision D8 — the store had no callers. This row described the surviving plumbing until 2026-09-21; there is none |
| **Routing** | `ghost_text` and `reasoning` stay inactive; VS Code has no model picker UI yet |

---

## VS Code extension internals

### Architecture

- `src/daemonClient.ts` — extension-host-only module that owns the Unix
  socket: reads the daemon's lockfile, connects, frames/parses newline-
  delimited JSON, and exposes a small async interface
  (`preflightHandshake`, `streamPrompt`, `applyEdit`). This is a straight
  TypeScript reimplementation of `clients/tui/daemonconn.go` + `stream.go`
  (and, for `applyEdit`, of the daemon's `ApplyEditRequest` handler) — the
  wire format is already JSON, so no new dependency and no Go sidecar is
  needed. `streamPrompt`'s final `TokenResponse` may carry `edit_proposals`;
  `applyEdit` sends the accepted block back verbatim on its own connection
  and relays the daemon's `ApplyEditResponse` (applied + backup dir, or the
  exact gate-refusal string) — no gate is reimplemented in TypeScript.
- `src/chatPanel.ts` — creates the webview panel, keeps the conversation
  transcript (source of truth for building `PromptRequest.History`, mirrors
  `buildHistory` in `clients/tui/chat.go`), tracks the single pending edit
  proposal (cleared on apply, skip, or a new prompt so a lagging click can
  never target a stale block), and relays daemon events to the webview via
  `postMessage`. The webview cannot open a socket itself — all daemon I/O
  lives here.
- `media/main.js` — runs inside the sandboxed webview: renders the
  transcript, a grounding indicator, the edit-proposal diff (whole-block
  red/green, matching the TUI's non-LCS rendering) with Apply/Skip buttons,
  the apply result (applied + backup-dir hint, or the refusal reason), and
  forwards user input up via `postMessage`. No daemon access.

### Try it

```bash
# Terminal 1: start the daemon as usual (see repo root README)
cd /path/to/repo
set -a && source .env && set +a
./daemon/mochiii-daemon

# In this directory:
npm install
npm run compile
```

Then open this `clients/vscode` folder as a VS Code workspace and press
`F5` to launch an Extension Development Host. Run the command
**"Mochiii: Open Chat"** (Ctrl/Cmd+Shift+P). Any cross-session history
the daemon has for its workspace renders before you type anything; sending
a prompt streams the grounded answer back token-by-token.

If the model's answer includes a SEARCH/REPLACE edit block, the panel
renders it as a diff with **Apply**/**Skip** buttons right below the
answer. Apply sends the block to the daemon as-is; the daemon runs it
through `editapply.PrepareEdit` (exact-match, ambiguity-refuse, workspace
confinement, secret-file refusal, syntax gate) before writing + backing it
up, and the panel shows whatever the daemon reports — a success line with
the backup dir, or the exact refusal string, file untouched either way.

## Attaching files with `@` (terminal)

Type `@` in the prompt for a list of the project's files; typing narrows it. Tab takes the
highlighted name (enter too, unless the name is already typed out), the arrows move, esc
closes the list. A folder opens the list inside it. `@app/retry.go:40-90` sends those lines.

On send, the daemon reads each name through the same gate as `read_file`. It sends at most
8 files, 64 KB each and 200 KB in all, numbered, scrubbed and fenced. It says under the
question what it attached, or why not: a file outside the project, inside `.git` or `.mochiii`,
with a secret's name, a link that leads out, or a binary file is not attached. The chat keeps
what you typed, not the file, and a later question does not send it again. Design:
[`MENTIONS.md`](MENTIONS.md).

## Rewind (terminal)

`/rewind`, or esc twice with nothing running and nothing typed, lists this chat's
questions, newest first. Choose one with enter, then:

- `c` (or enter): the conversation and the files go back to before it;
- `o`: the conversation only;
- `f`: the files only.

The files are what Mochiii's review applied (restored, or removed if the edit
made them), and what the agent deleted or moved for this chat. A file changed
since is never overwritten; it is named and left as it is. What a git or installer
command changed in the project comes back too; git's history and your own editing do not. The chosen
question comes back to the prompt.

`/undo` puts back the files the last answer changed and keeps the conversation.

Questions from before this window opened (a chat resumed from `/history`) rewind
the conversation only, and nothing before a summary of earlier messages can be
rewound. See [`REWIND.md`](REWIND.md).

## Images with a question (terminal)

Drag a picture onto the terminal (or paste its path), name one in the project with `@shot.png`,
or press ctrl+v with a picture on the clipboard (macOS and Windows always; Linux with `wl-paste`
or `xclip` installed). Each shows as a chip above the prompt, at most 4; backspace on an empty
prompt removes the last. The question is sent as `[image 1: error.png] …`, and the line under it
says what went or why not.

The daemon reads each picture: PNG, JPEG, GIF or WebP, at most 20 MB and 50 megapixels (checked
before decoding), not from a credential location, and in the project only through the gate
`read_file` uses. It scales it to at most 1568 px and encodes it again, which drops EXIF and
GPS. A model that refuses images is remembered, and a question with one to it then stops before
anything is sent: choose another with `/model`. `/team` phases and long-task segments each carry them. Pictures
go to the provider as they are; the secret scrubber reads text, not pictures. Design:
[`IMAGES.md`](IMAGES.md).

## Keeping an MCP server running between messages

Every MCP server starts at the top of a request and stops at its end. A browser
server then loses its page between "open the site" and "click login". For a
server you added, you can keep it running between the messages of one chat:

```text
/mcp-server keep browser       # keep it running in this chat
/mcp-server keep browser off   # start it fresh for each request again
/mcp-server                    # its line says "· kept running · idle 3 min"
```

The same command works in the terminal and in VS Code. It stops when you start
a new chat, open or rewind to another, change or remove the server, when the
daemon stops, or after 15 minutes unused (`mcp.keep_idle_minutes`, 1 to 120);
quitting the client leaves it to the last two. At most 4
servers are kept at once. Plan mode never uses a kept server, every call still
asks as before, and a project's `.mcp.json` cannot keep a server running. Text
a page gave the server in one message is still there in the next. The design
and its threat rows are in `docs/MCP_KEEP_RUNNING_DESIGN.md`.

