<p align="center">
  <img src="clients/vscode/media/icon.png" alt="Mochiii" width="128">
</p>

<h1 align="center">Mochiii</h1>

<p align="center">
  An AI coding agent that knows your codebase, in VS Code and in your terminal.
</p>

<p align="center">
  <a href="https://marketplace.visualstudio.com/items?itemName=MochiiiAIAgent.mochiii-vscode"><img src="https://img.shields.io/badge/VS%20Code-Marketplace-e86a92?logo=visualstudiocode&logoColor=white" alt="Get it on the VS Code Marketplace"></a>
  <a href="https://www.npmjs.com/package/mochiii"><img src="https://img.shields.io/npm/v/mochiii?label=npm&color=e86a92" alt="npm version"></a> <a href="LICENSE"><img src="https://img.shields.io/github/license/Rav-2007/codeterminal-core?color=555" alt="License: Apache-2.0"></a>
  <img src="https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-555" alt="Platforms: Linux, macOS and Windows">
</p>

<p align="center">
  <a href="https://www.mochiii.in/">Website</a> ·
  <a href="https://marketplace.visualstudio.com/items?itemName=MochiiiAIAgent.mochiii-vscode">Install for VS Code</a> ·
  <a href="docs/REFERENCE.md">Docs</a> ·
  <a href="https://github.com/Rav-2007/codeterminal-core/issues">Report a bug</a>
</p>

---

Mochiii reads your project, answers questions about it, writes and fixes code,
runs your tests, and works through long tasks. You choose how much it does
without asking, and every edit it applies is backed up and can be undone. Your
code is indexed on your own machine, and you choose the model provider that
answers.

## Install

One command installs Mochiii's terminal app. On **macOS or Linux**:

```bash
curl -fsSL https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.sh | sh
```

On **Windows**, in PowerShell:

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.ps1 | iex"
```

Or, with [Node.js](https://nodejs.org) 18 or later, the same command on every
system:

```bash
npm install -g mochiii
```

Then, inside a project folder:

```bash
mochiii
```

If `mochiii` is not found in the terminal you installed from, run the line the
installer printed last, or open a new terminal.

The first run asks which AI provider to use, for its API key and for a model,
and offers to index the folder so Mochiii can search your code.

The installer downloads the build for your computer from the
[latest release](https://github.com/Rav-2007/codeterminal-core/releases/latest),
checks it against the release's checksums, puts `mochiii` on your `PATH` and
downloads the local code-search model, once per computer. It needs no
administrator rights. The
[reference](docs/REFERENCE.md#install-update-and-uninstall) lists every option.

### VS Code

Install **Mochiii** from the
[VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=MochiiiAIAgent.mochiii-vscode),
or from a terminal:

```bash
code --install-extension MochiiiAIAgent.mochiii-vscode
```

Click the lotus icon in the Activity Bar, paste an API key when asked, and
start asking.

### Update and uninstall

To update, run the install command again (with npm:
`npm install -g mochiii@latest`). To remove Mochiii on macOS or Linux:

```bash
curl -fsSL https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.sh | sh -s -- --uninstall
```

On Windows, in PowerShell:

```powershell
$env:MOCHIII_UNINSTALL="1"; irm https://github.com/Rav-2007/codeterminal-core/releases/latest/download/install.ps1 | iex
```

Your keys, models and saved chats stay in `~/.mochiii` unless you also pass
`--purge` (on Windows, set `$env:MOCHIII_PURGE="1"` too). Installed with npm,
run `mochiii --stop` in each project folder you used, then
`npm uninstall -g mochiii`.

## Features

### Knows your codebase

Mochiii indexes your project on your machine and finds the code that matters for
each question. The index updates as you save, so answers match the code you have
now.

### You choose what waits for you

In VS Code, a chat's mode decides. **Auto**, where a new chat starts, reads,
searches and edits inside the project without asking, and asks before running a
command, reaching outside the project, using another program's tool, or changing
`MOCHIII.md`. The terminal's auto-approve follows the same rule. **Manual** shows each change as a diff
that waits for your Apply, and asks before each command. **Plan** reads your code
and writes a plan, and edits nothing. In the terminal app, each change and command
waits for you unless you turn on auto-approve (`ctrl+space`). Either way an
applied change can be undone in one step.

### Agent mode

Mochiii can read files, search, run commands and tests, and look things up on the
web. Whether a call waits for your approval depends on the mode above, and an
answer that used the web lists the pages it read.

### Long tasks

`/debug`, `/fix` and `/refactor` handle work that is too big for one reply.
Mochiii reproduces the problem, fixes it at the root, and finishes only when the
build or tests pass. `/hunt` looks for real bugs and proves each one with a
failing run. Every task has a time and spend budget, and you can pause it and
pick it up later.

### Build from a spec

`/spec` writes down what you want built. `/spec build` builds it tests-first, and
`/spec check` grades the result against the spec.

### Rules that stick

`/remember tests here run with make check` saves a rule for the project, and
every later chat follows it.

### Instructions that come with the project

Put `MOCHIII.md` at the root of a repository (how to build and test it, its
conventions, what not to touch) and commit it. Mochiii asks once per project
whether to use it; from then on every question there is answered with it.
`/instructions` writes one, drafts one from the code for you to review, or
starts from a `CLAUDE.md` or `AGENTS.md` you already have.

### From a script or CI

`mochiii -p "fix the failing test" --task fix --allow edit,run --output json`
runs one question with nobody at the terminal: what it may do is said by
`--allow`, the rest is refused by the daemon, and the exit code says how it
ended. See [docs/HEADLESS.md](docs/HEADLESS.md).

### Your own commands

A Markdown file is a command: `.mochiii/commands/fix-lint.md` in a project is
`/fix-lint` there, and `~/.mochiii/commands/standup.md` is `/standup`
everywhere. `$ARGUMENTS` in it is what you type after the name.
`/commands new <name>` writes one to fill in.

### Skills

A skill is a procedure Mochiii follows when a request matches it:
`~/.mochiii/skills/release-notes/SKILL.md` says, in a line, when to use it,
then how. The model opens one when it fits; `/skills release-notes <request>`
runs it yourself. Claude Code's skills work as they are (`/skills import`), and
skills shared on GitHub come in after you have read them (`/skills add <link>`).
A skill can only narrow what Mochiii may do. See [docs/SKILLS.md](docs/SKILLS.md).

### Long chats keep what you said

When a chat outgrows what is sent to the model, its older messages are
summarised instead of dropped, and the newest stay word for word. You still see
every message; the model still knows what you asked for first. A chat you `/save`
keeps every message — before or after it was summarised — never the summary.

### GitHub

Read issues and pull requests, and see why CI failed, without leaving the chat:
`/issue 104`, `/pr 31 log`.

### MCP servers

`/mcp` opens a panel of your MCP servers, with what each one needs. Press `a` and
paste the JSON from a server's setup page (one server, or a whole `mcpServers`
block), or give a command or a URL. Its tools are ready on your next question.

```text
/mcp-server add files npx -y @modelcontextprotocol/server-filesystem ~/notes
```

### Spending limits

`/usage` shows tokens and cost from your provider's own bill. When a session or a
day reaches its spending limit, Mochiii stops and asks before going on.

### Files in VS Code

Attach PDFs (scanned ones too), Word, Excel, PowerPoint and images. They are read
on your machine.

## Works with any model

Pick one of these providers and paste its key. For most of them, Mochiii can tell
the provider from the key itself.

| | | |
|---|---|---|
| OpenRouter | OpenAI | Anthropic |
| Google Gemini | NVIDIA | Groq |
| DeepSeek | xAI | Mistral |
| Together | Fireworks | Cerebras |
| Moonshot | Hugging Face | SambaNova |
| DashScope | Z.ai | |

Or keep everything on your computer with a local model server: Ollama,
LM Studio, llama.cpp or vLLM. Start one (for Ollama: `ollama serve`, then
`ollama pull qwen2.5-coder:7b`), and in Mochiii pick **On this computer** from
`/provider`, or run `/connect local`. No key is needed.

A model on your computer gets the code that matters with each question, and no
tools, until you type `/agent on`. Mochiii then checks what that model can do,
with a few small test questions on your computer, and uses it the way it can:

- **Full agent:** tools to read, search, run and edit.
- **Compact agent:** five tools and short instructions, for a model with a small
  context window, or one that only uses tools when its instructions are short.
- **Chat:** for a model that cannot call tools. It answers with your code, and
  you review any edit it proposes.

`/web on` lets the tools reach the internet; it stays off until you turn it on.
Mochiii also fits the code it sends into the model's context window, and says
how to make that window bigger.

The environment variables work too (`MOCHIII_API_BASE=http://localhost:11434/v1`,
`MOCHIII_MODEL=qwen2.5-coder:7b`); in VS Code, use the `mochiii.apiBase` and
`mochiii.model` settings.
Switch provider or model at any time with `/provider` and `/model`.

## Commands

Type `/` in the chat to see them all, `@` to attach a file of your project to a question, and drag in a picture (or press ctrl+v) to ask about it. `/rewind` (or esc twice) goes back to before an earlier question, and puts back the files its answers changed.

| Command | What it does |
|---|---|
| `/provider` · `/model` | Choose a provider, key and model |
| `/agent` · `/web` | Tools, and internet tools, for a model on your computer (off until you turn them on) |
| `/account` | What you are connected to, and what you have spent |
| `/spec` | Write a spec, then `/spec build` and `/spec check` |
| `/debug` · `/fix` · `/refactor` · `/hunt` | Start a long task |
| `/task` | See, resume or review the current long task |
| `/team` | A researcher and a coder work on your question together |
| `/review` · `/test` · `/explain` · `/doc` | Quick one-off jobs |
| `/remember` · `/rules` · `/forget` | Rules for this project |
| `/instructions` | This project's `MOCHIII.md`: write, draft, show, use or not |
| `/commands` | Your own commands from `.md` files, and this project's |
| `/github` · `/issue` · `/pr` | Your project's GitHub repository |
| `/mcp` · `/mcp-server` | Add, fix, pause or remove MCP servers in a panel, or by command |
| `/save` · `/resume` · `/history` | Keep and reopen chats |
| `/usage` · `/budget` | Tokens, cost and spending limits |
| `/compact` · `/clear` | Shrink the chat, or start a new one |

Some of these are in the terminal app only for now.
The [reference](docs/REFERENCE.md#slash-commands) covers every command in detail.

## Privacy

- Your code is indexed and searched on your own machine. Nothing is uploaded to build the index.
- Your question, and the parts of your code that answer it, go only to the model provider you chose. Text that looks like an API key is masked before it leaves.
- Keys are stored on your machine, readable only by you, and sent only to the provider that issued them.
- Nothing on your machine listens on the network.

The [security model](SECURITY_MODEL.md) explains what Mochiii protects and what it does not.

## Platform support

| | Terminal app | VS Code extension |
|---|---|---|
| Linux x64 | ✓ | ✓ |
| Linux ARM64 | ✓ | — |
| macOS, Apple Silicon | ✓ | not yet |
| Windows x64 | ✓ | ✓ |
| Windows on ARM | ✓ (the x64 build, under Windows' emulation) | — |

- On Linux, code search needs glibc 2.27 or newer (Ubuntu 18.04+, Debian 10+,
  RHEL 8+, Fedora 28+). On older or musl systems everything else works and the
  installer says so.
- On Windows, code search needs the Microsoft Visual C++ runtime, which most PCs
  already have; the installer tells you if yours does not.
- **Intel Macs are not supported:** the engine that runs the code-search model,
  onnxruntime, has no Intel Mac build.

## Documentation

| Read | For |
|---|---|
| [Reference](docs/REFERENCE.md) | Every command, setting and environment variable, and how each part works |
| [Spec workflow](docs/SPEC_WORKFLOW.md) | Building to a spec with `/spec` |
| [Security model](SECURITY_MODEL.md) | The threat model |
| [VS Code extension](clients/vscode/README.md) | The extension's own guide |

## Development

Start with the [developer handoff](docs/HANDOFF.md). Install the git hooks once
per clone:

```bash
make hooks
```

Run the same checks CI runs:

```bash
make check
```

To run the terminal app from a checkout instead of an install, you need
[Go 1.26.12 or newer](https://go.dev/dl/); no C compiler is needed:

```bash
./run-tui.sh
```

## License

Mochiii is open source under the [Apache License 2.0](LICENSE). Contributions
are welcome. They are made under the same licence, with a DCO sign-off on each
commit. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to send a change and
the rules every change to `main` must pass. Third-party code keeps its own
licences, which are listed in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt).

---

<p align="center"><em>“Hands of love by India”</em></p>
