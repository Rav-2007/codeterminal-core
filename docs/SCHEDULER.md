# Scheduled jobs

Roadmap P2, "Scheduler". Approved by the owner on 2026-12-10 and built the same day, for Linux and macOS; Windows (Task Scheduler) on 2026-12-11.

## What a job is

A job is a [headless run](HEADLESS.md) that the computer's own timer starts on a schedule: systemd's user timers on Linux, launchd's agents on macOS, Task Scheduler on Windows. Nothing of Mochiii keeps running between runs. Each run is capped, checked before it asks the model anything, and recorded.

```text
$ mochiii jobs add morning-tests --schedule "weekdays 09:00" -p "Run the tests; if any fail, say which and why." --allow run
A job for ~/work/api:
  morning-tests  weekdays at 09:00 (next: Fri 11 Dec 09:00)
  asks           "Run the tests; if any fail, say which and why."
  may            read and search the project, propose changes, run its build and tests in a private copy, sandboxed
  never          change your files, run a shell, read outside the project
  each run       stops at 500,000 tokens or 30 minutes, and within today's limit
  started by     systemd's user timer mochiii-job-morning-tests.timer, while you are logged in
                 (a run missed while the computer was asleep happens once when it wakes)
Add it? [y/N]
```

| Command | What it does |
|---|---|
| `mochiii jobs` | every job: its project, schedule, next run, and how the last run went, with its cost; it flags a job whose program is gone or whose timer is not set |
| `mochiii jobs add <name> --schedule "…" -p "…"` | adds one, after a typed `y`; takes the headless flags `--allow`, `--model`, `--task`, `--plan`, `--skill`, `--trust-project`, `--max-calls`, `--max-tokens`, `--max-usd`, `--timeout` and `--workspace` |
| `mochiii jobs run <name>` | runs it now, as the timer would |
| `mochiii jobs show <name> [--diff]` | the last run's answer, or with `--diff` the changes it proposed; `mochiii jobs apply <name>` then writes the ones you type `y` for, at a terminal (rule 1) |
| `mochiii jobs remove <name>` | takes its timer away, then its files, after a typed `y` |

In the chat, at launch:

> ◷ Job morning-tests ran 2h ago: done · 41k tokens · $0.02
> /jobs morning-tests shows its answer

`/jobs` lists this project's jobs and their last runs; `/jobs <name>` shows the last run's answer, plain, as `/history` shows a saved chat. Both are said locally and never sent to the model.

## The rules

1. **A job proposes; it never writes your files.** `--allow edit` is refused, when the job is added and at every run. Nobody reviews a change made at 3 a.m., and the checkout may hold work in progress. With `--allow run`, builds and tests run in the turn's private working copy, so `--task fix --allow run` still checks its own fix. The proposed changes are kept with the run, and `mochiii jobs show <name> --diff` prints them. `mochiii jobs apply <name>` writes them later, only at a terminal, after a typed `y` for each change, through the chat's edit path with one backup (`mochiii edits undo` puts the files back). A change whose text is no longer in its file, or that is outside the project, is refused, and a run's changes are gone through once (`clients/tui/jobsapply.go`; approved 2026-12-12).
2. **Only a person at a terminal adds or removes a job.** Both need stdin to be a terminal and a typed `y`. There is no tool, MCP surface or daemon request that makes a job (see the threat model below).
3. **Schedules.** `hourly`, `every 2h|3h|4h|6h|8h|12h`, `daily HH:MM`, `weekdays HH:MM`, `weekly <day> HH:MM`, in local time. Nothing runs more often than hourly.
4. **Every run is capped.** 500,000 tokens and 30 minutes unless the job sets its own (`--max-tokens`, `--max-usd`, `--timeout` up to 2 h). A job without a token or dollar cap is refused. Today's limit (`/budget`) holds jobs too: it is the same limit as the chat's.
5. **Checks before anything is asked.** A run stopped by one of these spent nothing, and its record says "stopped before asking the model":
   - the job file is read and checked again: private, the user's own, not a symlink, and held to every rule above;
   - the project folder still resolves to the folder the job was added for;
   - the background service starts;
   - a key is stored (`error:no_key`: a headless run with no key now stops before sending, every headless run, not only jobs);
   - today's limit is not reached (the daemon's `spend_limit`, before any model call).
6. **One run at a time.** A run of a job that is still going makes the next one "skipped". Jobs on one project run one after the other: a run waits for another job on its project for up to its own limit and five minutes, then is skipped. So one job never stops a background service another is using, and no run waits for ever.
7. **The background service.** A run uses the project's service if one is running and leaves it running. If it had to start one, it stops it when it ends.
8. **The environment.** A job keeps only `HOME`, `PATH`, `LANG`, `LANGUAGE`, `LC_*`, `TZ`, `TMPDIR`, the `XDG_*` folders and the proxy variables, from the shell it was added in. On Windows its own list, whatever the case of the name: `Path`, `PATHEXT`, `SystemRoot`, `windir`, `ComSpec`, `USERPROFILE`, `HOME`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP`, the program and user folders, `TZ`, `LANG` and the proxies. Never `MOCHIII_*`, never a key: a job finds its key where `mochiii connect` stored it. A value with a control character is refused rather than dropped. `mochiii jobs run` runs with the same environment, so a run by hand is the timer's run.
9. **Records.** One file per run under Mochiii's state folder (`~/.local/state/mochiii/jobs/<name>/runs/`, or under `$XDG_STATE_HOME`; `%LOCALAPPDATA%\mochiii\jobs\` on Windows); the newest 50 are kept. A record holds what `--output json` prints, when the run started and ended, what started it (the timer or you), and why it ended.
   - A record still saying "running" whose job lock is free was killed: it reads as interrupted.
   - "The last run" is the newest record that is not a skip. A skip is newer than the long run it waited on, and must not hide that run's answer; `/jobs <name>` says how many skips came after.
10. **Telling you.** At launch, one line per job of this project whose newest run in the last seven days has not been shown, at most three, then "and N more". Each is shown once. Everything read back from a record is sanitised before it reaches the terminal.

## Threat model: the agent can never create a job

A job runs with nobody watching, so the question is whether anything other than the person can make one.

- **No surface.** The jobs code is in the terminal client and is reached only by the `mochiii jobs` command. No tool, MCP server, daemon request or slash command creates, changes or removes a job. `/jobs` only reads. `jobs apply`, the one command that writes the project, needs a terminal on stdin and a typed `y` for each change, which nothing the agent runs has (below).
- **Not through a command the agent runs.** `add` and `remove` need a terminal on stdin and a typed `y`. `run_command` runs with stdin closed, and auto-approve asks the person before every command (`daemon/autorule.go`). A headless run, and so a job, never has `run_command` at all.
- **Not through the timer's own tools.** `crontab`, `at`, `systemctl`, `systemd-run`, `launchctl` and `schtasks` cannot be added to `sandbox_exec`'s programs, nor can `cmd`, `powershell`, `pwsh`, `conhost`, `wscript` or `cscript`, which would run them (`deniedExtraPrograms`, `daemon/mcpconfig.go`).
- **Not by writing the files.** The agent's edits are confined to the project (`editapply`), and Mochiii's state folder, where jobs live, can never be read or written by it (`daemon/outsideread.go`). A timer's file outside the project (`~/.config/systemd/user`, `~/Library/LaunchAgents`, Task Scheduler's library) is outside its reach.
- **A job file changed on disk** is held to the same rules at every run: one edited to write files, run uncapped or carry a key is refused, and so is one that is not the user's, is group- or world-writable (on Windows: its access control lets anyone but the user, SYSTEM and Administrators write it), or is a symlink.
- **What the timer runs** is fixed: the program's path and `jobs run <name> --timer`. The unit, plist and task file are written with every value escaped (`%`, `$`, quotes and XML), a control character anywhere is refused, and so is a `"` in a Windows program path.

**What this does not cover.** A user who sets `run_command` to `allow` in the config has given the agent a shell, and a shell can schedule anything (`crontab -e`). No rule of Mochiii's can hold against that, and jobs add nothing to it.

## On each system

| | Linux | macOS | Windows |
|---|---|---|---|
| **Timer** | `mochiii-job-<name>.service` and `.timer`, written to the job's folder and linked into the user's systemd (`systemctl --user link`, then `enable --now`) | `~/Library/LaunchAgents/mochiii.job.<name>.plist`, loaded with `launchctl bootstrap gui/<uid>` | task `mochiii-job-<name>`, from a task file in the job's folder (`schtasks /Create /XML`); the run starts through `conhost --headless`, so it opens no window |
| **Schedule** | `OnCalendar=` | `StartCalendarInterval` | a calendar trigger from the next run; hourly and every N hours repeat for the day |
| **A run missed while asleep or off** | runs once at the next boot or wake (`Persistent=true`) | runs once on wake (launchd coalesces); one missed while the Mac was off does not | runs once when the computer is back (`StartWhenAvailable`) |
| **A run that hangs** | stopped by `TimeoutStartSec`: the wait for another job, the run's limit, and five minutes | nothing times out a launchd agent, so the run's own limits end it | stopped by `ExecutionTimeLimit`, the same total as on Linux |
| **When it runs** | while you are logged in (no linger) | while you are logged in at the Mac | while you are logged in (`InteractiveToken`: Windows keeps no password), on battery too |
| **Removed by** | `stop`, `clean`, `reset-failed`, `disable` | `launchctl bootout`, and the plist deleted | `schtasks /End`, then `/Delete` |

`add` refuses, saying why, where systemd has no user manager (WSL 1, most containers) or launchd has no login session, or Task Scheduler does not answer. On other systems (the BSDs), `mochiii jobs` says where jobs run, and changes nothing.

**When the program moves.** A timer starts the program at the path it was added with. After an install to a new place, or an uninstall, it cannot start, and no record is written; `mochiii jobs` flags "the program this job starts is gone". The uninstall instructions say to remove jobs first ([`REFERENCE.md`](REFERENCE.md)).

## Where it lives

| Part | File |
|---|---|
| The job, its rules, the store, the records | `clients/tui/jobs.go` |
| The schedule grammar, the next run, the systemd and launchd forms | `clients/tui/jobschedule.go` |
| The timer interface; systemd; launchd; Task Scheduler; this system's | `clients/tui/jobtimer.go`, `jobtimer_systemd.go`, `jobtimer_launchd.go`, `jobtimer_schtasks.go`, `jobtimer_linux.go`, `jobtimer_darwin.go`, `jobtimer_windows.go`, `jobtimer_other.go` |
| One run: locks, checks, the headless run, the record; the environment kept | `clients/tui/jobsrun.go`, `jobslock_unix.go`, `jobslock_windows.go`, `jobenv.go` |
| `mochiii jobs`; `jobs apply` | `clients/tui/jobscli.go`; `clients/tui/jobsapply.go` |
| The launch line, `/jobs` | `clients/tui/jobsview.go` |
| The no-key stop | `runHeadless`, `clients/tui/headless.go` |
| The one binary's `jobs` row | `daemon/jobscmd.go`, `daemon/subcommands.go` |

**Files kept at their line count:** the terminal's `main.go` and `slash.go`, edited in place. The retrieval eval indexes files in fixed windows of lines, so new code went into new files, and the documents this change touched were edited in place.

## Tests

- **Schedule** (`jobschedule_test.go`): every form, and garbage, sub-hourly and bad times refused; the next run across midnight, a weekend, a year and both DST changes, including both instants of a repeated hour; the exact systemd and launchd forms.
- **Store** (`jobs_test.go`): names checked before any path is built; modes; a file that is a symlink, someone else's or writable by others refused; every rule held again at every run; the environment allow-list; pruning to 50; a killed run read as interrupted; the seen mark.
- **Timers** (`jobtimer_test.go`, `jobtimer_schtasks_test.go`), against a fake command runner: the exact unit, plist and task text; each schedule's trigger; escaping, and newlines and quotes refused; the command sequences to add and remove; no user manager; no home folder; no `SystemRoot`; the task file's UTF-16.
- **A real launchd agent** (`jobtimer_darwin_test.go`), on CI's macOS runner: bootstrapped, started, run with the job's environment, booted out and gone. It runs with `-v` in the `cross` job's last step, so a skip reads as one. **A real Task Scheduler task** (`jobtimer_windows_test.go`), on CI's Windows runner, the same way: registered, started, run with the job's arguments and no visible window, deleted and gone. On Windows the store's owner and access control, and LockFileEx, are tested too (`jobs_windows_test.go`).
- **Runs** (`jobsrun_test.go`), against the fake daemon: a run recorded with its answer and proposed change, nothing written; no key and today's limit stop before anything is sent; a run still going makes the next skipped; two jobs on one project one after the other; the wait ends; a project that is gone; the service stopped only when the run started it; the environment applied.
- **The command** (`jobscli_test.go`): add shows the job and asks; anything but `y` adds nothing; no terminal, `--allow edit`, `--save`, `--output`, `--keep-daemon`, the home folder and a duplicate refused; a timer that fails leaves no job; remove takes the timer first; list, show and run. **Apply** (`jobsapply_test.go`): no terminal writes nothing; n skips, y writes, and the backup holds the file as it was; a stale change is refused before it is asked about; a change outside the project, even one written into the record by hand, is never written; an empty answer skips; a run's changes are gone through once; a moved project writes nothing; a run keeps its exact changes, and `--output json` does not change.
- **The chat** (`jobsview_test.go`): the launch line's wording for each way a run ends, once per run, this project only, at most three, sanitised; a skip never hides the run it waited on; `/jobs` and `/jobs <name>`; a source guard that only the launch says job runs.
- **Headless** (`headless_test.go`): a run with no key sends nothing and exits 1 with `error:no_key`.
- **The daemon** (`daemon/jobscmd_test.go`): the timer's command line reaches the `jobs` row; refused under the daemon's name; no scheduler can be an extra program.

## Not built

- **Windows seen on a desktop.** CI's Windows runner is Windows Server; no run has been watched on a Windows 10 or 11 desktop, where Windows Terminal may host consoles.
- **Applying a job's changes from the chat.** `mochiii jobs apply` is the terminal's (rule 1); `/jobs` only reads, because applying there would put changes no turn made in the chat's approval panel.
- **Jobs that write on a branch of their own; desktop notifications; runs while logged out (systemd linger); making a job from the chat; VS Code.**
- **A question cut by a job.** If a job started the project's service and ends while a question in the chat is using it, that question is cut. The next question starts the service again (#178), and a long task cut that way is offered at the next launch. The full fix is a daemon that reports its open connections, a protocol field kept out of this change.
