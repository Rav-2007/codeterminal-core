# Headless runs: Mochiii from a script or CI

`mochiii -p "<question>"` with any of the flags below runs one question with
nobody at the terminal: no prompt, no questions, an answer on stdout (or one
JSON object), and an exit code a script can branch on.

```text
mochiii -p "fix the failing test in pkg/a" --task fix --allow edit,run --output json
```

`--prompt` (or `-p`) with **none** of these flags is the one-shot run it always
was, byte for byte: existing scripts do not change.

## What a run may do

Nobody is there to answer a question, so what a run may do is decided by
`--allow` before it starts, and every question is answered from it at once. A CI
job never waits.

| | |
|---|---|
| always | read, search, list, the repo map, compiler queries, and *propose* edits |
| `--allow edit` | the proposed edits are written to the checkout at the end, with a backup (`mochiii edits undo` takes a run back). Without it they are printed as diffs and nothing is written, and the model is told so, so its answer proposes rather than claims a fix |
| `--allow run` | `sandbox_exec` (go, npm, make, cargo …), offered only where the daemon can confine it |
| `--allow web` | web search and fetch. Off by default: an issue's text or a log is a way in, and a CI job is full of tokens |
| `--allow mcp:<server>` | that MCP server's tools |

**Never, whatever the flags**, and enforced by the daemon, not the client:
`run_command` (an unsandboxed shell with the job's whole environment), code the
daemon cannot confine, a read outside the project, a command in the project
itself rather than in a working copy, and a third-party server the run was not
given. An edit outside the project is never written either. Every yes the run
gives is audited as `headless_allow` and every no as `headless_deny`, so the log
never says a person answered.

## Flags

| Flag | |
|---|---|
| `-p`, `--prompt "<text>"` | the question |
| `--allow edit,run,web,mcp:<server>` | above |
| `--output text\|json` | `text`: the answer on stdout, everything else on stderr (the tool lines, and what the model said before each tool call). `json`: one object at the end. Either way the answer is the model's last reply, printed when the run ends |
| `--task fix\|debug\|refactor\|hunt` | run it as a long task, as `/fix` does in the chat. `--task fix` only finishes when the build or tests pass |
| `--plan` | plan only: nothing is changed or run |
| `--max-calls N` | stop after N tool calls. The daemon ends the turn there with an answer from what was done, and the bill is in `usage` |
| `--timeout D` | stop after D (`10m`, `90s`), the same way. A `--task` run is stopped by the client instead, as is a run against an older daemon |
| `--model <tier>` | a tier from `models.json` |
| `--trust-project` | use the project's `MOCHIII.md` and skills. Without it a run uses neither, whatever was answered in the chat: a CI checkout is not the project you said yes to. Your own skills (`~/.mochiii/skills`) are always used |
| `--skill <name>` | run that skill for the question: it goes beside the question, and its `allowed-tools`, if any, are the run's only tools ([SKILLS.md](SKILLS.md)). Not with `--task` |
| `--save <name>` | keep the run as a saved chat. Otherwise nothing is stored |

The provider's key comes from the environment (`MOCHIII_API_KEY`,
`MOCHIII_API_BASE`) or from `mochiii connect`, as for the daemon. The code index
is not built: exact search and grep need no model download, so a run starts in
seconds.

## Exit codes

| Code | |
|---|---|
| 0 | done |
| 1 | an error (the message says which) |
| 2 | a usage error in the flags |
| 4 | the run asked for something `--allow` did not give. The output names the flag (`denied`) |
| 5 | it did not finish: `--max-calls`, `--timeout`, the daemon's own step or time limit, or a `--task` that ended unfinished. `stop` says which |
| 130 | interrupted |

## The JSON (`--output json`)

```json
{
  "schema": 1,
  "result": "the answer",
  "stop": "done",
  "edits": [{"file": "pkg/a/a.go", "applied": true, "diff": "- old\n+ new"}],
  "denied": [{"tool": "sandbox_exec", "needs": "--allow run"}],
  "tools": [{"tool": "sandbox_exec", "target": "go test ./pkg/a", "outcome": "ok"}],
  "usage": {"calls": 6, "prompt_tokens": 41200, "completion_tokens": 900, "cost_usd": 0.021},
  "model": "the model that answered",
  "instructions": {"file": "MOCHIII.md", "used": false},
  "task": {"mode": "fix", "state": "finished", "last_check": "go test ./pkg/a", "last_check_passed": true},
  "duration_ms": 48000,
  "backup_dir": "…/.mochiii/backups/…"
}
```

`stop` is `done`, `incomplete:<reason>` (a limit, an interruption, or
`incomplete:task_<state>` for a long task that did not finish) or
`error:<class>`. With `--task`, `task` is the task's last status: its `state` is
`finished` only when it finished. A run whose `stop` is not `done` never exits 0. **Within one `schema` number, fields are
only ever added**, never renamed or removed; a script that reads these names
keeps working.

## In GitHub Actions

```yaml
on:
  workflow_dispatch:
  issues:
    types: [labeled]

permissions:
  contents: write
  pull-requests: write

jobs:
  fix:
    if: github.event_name == 'workflow_dispatch' || github.event.label.name == 'mochiii-fix'
    runs-on: ubuntu-24.04
    steps:
      - uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262
      - name: Install a pinned Mochiii
        run: |
          curl -fsSL -o install.sh https://github.com/Rav-2007/codeterminal-core/releases/download/v${MOCHIII_VERSION}/install.sh
          echo "${INSTALL_SHA256}  install.sh" | sha256sum -c -
          sh install.sh --version "${MOCHIII_VERSION}"
        env:
          MOCHIII_VERSION: "x.y.z"        # a release with headless runs
          INSTALL_SHA256: "<the sha256 of that release's install.sh>"
      - name: Fix
        run: mochiii -p "Fix the failing tests." --task fix --allow edit,run --output json > result.json
        env:
          MOCHIII_API_KEY: ${{ secrets.MOCHIII_API_KEY }}
          MOCHIII_API_BASE: https://integrate.api.nvidia.com/v1
      - name: Open a pull request
        run: |
          git switch -c mochiii/fix-${{ github.run_id }}
          git commit -am "Fix the failing tests (Mochiii)" && git push -u origin HEAD
          gh pr create --fill
        env:
          GH_TOKEN: ${{ github.token }}
```

The installer checks the archive against the release's `SHA256SUMS-archives`;
the checksum line above checks the installer itself.

**The fork rule.** A run triggered by a pull request from a fork is code and
text written by someone outside the project. Never give such a run
`--allow edit,run` together with a token that can write, and never run Mochiii
on `pull_request_target` with the fork's text as its question: that event runs
with the base repository's secrets. A published GitHub Action is a later,
separate decision.

## Not in this version

`--output stream-json` (one line per event), `--max-usd` (a spend cap for one
run), stopping a daemon the run started (`--keep-daemon`), and piping text into
`-p` as an attachment come next.
