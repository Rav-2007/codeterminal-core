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
| `--allow run` | `sandbox_exec` (go, npm, make, cargo …) and a skill's own scripts (`run_skill_script`, without network), offered only where the daemon can confine them |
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
| `--output text\|json\|stream-json` | `text`: the answer on stdout, everything else on stderr (the tool lines, and what the model said before each tool call). `json`: one object at the end. `stream-json`: one object per line as things happen, the same object last (below). The answer is the model's last reply |
| `--task fix\|debug\|refactor\|hunt` | run it as a long task, as `/fix` does in the chat. `--task fix` only finishes when the build or tests pass |
| `--plan` | plan only: nothing is changed or run |
| `--max-calls N` | stop after N tool calls. The daemon ends the run there with an answer from what was done, and the bill is in `usage` |
| `--timeout D` | stop after D (`10m`, `90s`), the same way |
| `--max-tokens N` | stop once the run's calls have used about N tokens, prompt and completion together. It holds on every provider |
| `--max-usd D` | stop once the run has cost about D dollars (`0.50`). Only a provider that reports cost can be held to it: on one that does not, the run stops after its first call and says so. Use `--max-tokens` there |
| `--keep-daemon` | leave running the background service this run started. Without it, a run that had to start one stops it when it ends; one that was already running is left alone |
| `--model <tier>` | a tier from `models.json` |
| `--trust-project` | use the project's `MOCHIII.md` and skills. Without it a run uses neither, whatever was answered in the chat: a CI checkout is not the project you said yes to. Your own skills (`~/.mochiii/skills`) are always used |
| `--skill <name>` | run that skill for the question: it goes beside the question, and its `allowed-tools`, if any, are the run's only tools ([SKILLS.md](SKILLS.md)). Not with `--task` |
| `--save <name>` | keep the run as a saved chat. Otherwise nothing is stored |

The provider's key comes from the environment (`MOCHIII_API_KEY`,
`MOCHIII_API_BASE`) or from `mochiii connect`, as for the daemon. The code index
is not built: exact search and grep need no model download, so a run starts in
seconds. With no key in either place, the run stops before it sends anything: `stop` is `error:no_key`, exit 1.

## Exit codes

| Code | |
|---|---|
| 0 | done |
| 1 | an error (the message says which) |
| 2 | a usage error in the flags |
| 4 | the run asked for something `--allow` did not give. The output names the flag (`denied`) |
| 5 | it did not finish: `--max-calls`, `--timeout`, `--max-tokens`, `--max-usd`, the daemon's own step or time limit, or a `--task` that ended unfinished. `stop` says which |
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
  "usage": {"calls": 6, "prompt_tokens": 41200, "completion_tokens": 900, "cost_usd": 0.021, "cost_missing": false},
  "model": "the model that answered",
  "fallback": "answered by … (set only when the backup provider answered: PROVIDER_FALLBACK.md)",
  "instructions": {"file": "MOCHIII.md", "used": false},
  "task": {"mode": "fix", "state": "finished", "last_check": "go test ./pkg/a", "last_check_passed": true},
  "duration_ms": 48000,
  "backup_dir": "…/.mochiii/backups/…"
}
```

`stop` is `done`, `incomplete:<reason>` (`max-calls`, `timeout`, `max-tokens`,
`max-usd`, another limit, an interruption, or `incomplete:task_<state>` for a
long task that did not finish) or `error:<class>`. `usage.cost_missing` says a
call's cost was not reported, so `cost_usd` is a lower bound. With `--task`, `task` is the task's last status: its `state` is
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

## The limits

All four limits end a run in the daemon, `--task` runs included: the model
answers from what was done, the bill is in `usage`, and the exit code is 5. A
long task stopped this way is saved (`task.state` is `budget`, and its detail
names the limit). A limit is checked before each step, so a run can go past it
by the step in flight and the answer; `--max-tokens` keeps room for those.

## Streaming (`--output stream-json`)

One JSON object per line on stdout, each written as it happens, and nothing
else on stdout or stderr:

```json
{"type":"start","schema":1}
{"type":"tool","tool":"sandbox_exec","target":"go test ./...","phase":"running"}
{"type":"tool","tool":"sandbox_exec","target":"go test ./...","phase":"succeeded"}
{"type":"denied","tool":"web_fetch","needs":"--allow web"}
{"type":"text","text":"The test fails because "}
{"type":"task","task":{"mode":"fix","state":"running"}}
{"type":"result","schema":1,"result":"…","stop":"done","usage":{…}}
```

The last line is always `result`, with the fields of `--output json`, also when
the run fails. Within one `schema` number, types and fields are only added.

## Piping text in

```text
go test ./... 2>&1 | mochiii -p "why does this fail?" --output json
```

Text piped into a headless run, or a file redirected into it (`< build.log`), is
attached to the question once. It is marked as text to read, not instructions,
and it is scrubbed of secrets like the question is. Its last 8 KB are kept, since a log ends where it
failed, and the attachment says how much came before. The pipe is read to its
end, however long the program writing it takes; if nothing has come after two
seconds, one line on stderr says the run is waiting for it, and `</dev/null`
sends none. A plain `-p` with no headless flag does not read it.

## The background service

A run uses the background service already serving the folder. If there is
none, it starts one, and stops it when the run ends, so a CI job or a scheduled
run ([`mochiii jobs`](SCHEDULER.md)) leaves nothing behind. `--keep-daemon` leaves it running, for a script that
asks several questions in a row.

## Files and pictures

```text
mochiii -p "why does @app/retry.go:40-90 give up after one try?" --output json
mochiii -p "what is wrong on this screen?" --image ~/shot.png
```

An `@` name in the question attaches a file of the project, its lines
(`@a.go:40-90`), a folder's list of names, or a picture in the project, exactly
as in the chat ([`MENTIONS.md`](MENTIONS.md)). `--image <path>` attaches a picture from
anywhere the chat would take one, up to 4 (`.png`, `.jpg`, `.gif`); a relative
path is the script's own folder's. A path that is missing or not a picture is a
usage error (exit 2), and nothing is sent. A plain `-p` with no other flag
attaches `@` names too, and says what it attached on stderr.

The daemon reads, bounds and refuses as it does for the chat: a secrets file or a
path outside the project is not attached, and says why. What it did with each is
in the json as `attached` (`path`, `kind`, `lines`, `bytes`, `cut`, `refused`; an
empty list when there were none), as one `attached` line in `stream-json`, and
on stderr in text:

```text
↳ @app/retry.go lines 40-90 · 2 KB attached
↳ @.env not attached: it looks like a secrets file
```

A background service too old for them stops the run before anything is sent
(`error:daemon`), with the line that restarts it.

## Notices (2026-12-12)

Some answers are given in a way the person should know about. The first such case is a picture sent to a model that can't see pictures: its text is read by OCR on this machine and sent instead ([IMAGES.md](IMAGES.md)). A headless run says so in each output:

- **text:** one line on stderr: `note: this model can't see pictures, so the text in shot.png was read on this machine (OCR) and sent instead: …`
- **`--output json`:** a `notices` array, `[{"component": "picture_read_as_text", "detail": "…"}]`. The key is absent when there are none, so a run without a notice gives the same JSON as before.
- **`--output stream-json`:** a line `{"type":"notice","component":"picture_read_as_text","detail":"…"}`, sent when it happens.

The daemon's other notices (memory off, an index out of date, and so on) are not passed on, as before.
