# Scheduled jobs, the next three parts — design, part 1 approved

Roadmap phase E1 (the plan of 2026-12-12 in [`ROADMAP.md`](ROADMAP.md)). [`SCHEDULER.md`](SCHEDULER.md) lists what jobs do not do yet. This page designs three of them, each to be approved on its own:

1. **Applying a job's proposed changes**, after the person reads them.
2. **A desktop notification** when a run ends.
3. **Runs while logged out.**

**The owner's decisions, 2026-12-12:** part 1 approved and built (`mochiii jobs apply`, [`SCHEDULER.md`](SCHEDULER.md) rule 1); parts 2 and 3 not chosen, so not built. Every rule in [`SCHEDULER.md`](SCHEDULER.md) still holds, above all that a job never writes your files on its own and that only a person at a terminal adds or removes one. Nothing below adds a system dependency.

## 1. `mochiii jobs apply <name>`

**Today.** A run keeps its proposed changes in its record as `-`/`+` lines, made safe for the terminal, and `mochiii jobs show <name> --diff` prints them. Nothing can apply them: the exact text each change searches for is not kept, and the printed lines are not it.

**The design.**
- **The record keeps the exact changes.** It keeps each proposal's file, search text and replacement, as the daemon sent them, beside the printed lines. The record is already private to the user (`0600`, in Mochiii's state folder, which the agent can never read or write). `--output json` does not change.
- **`mochiii jobs apply <name>`** works on the last run's changes. Like `add` and `remove`, it needs a terminal on stdin. For each change it shows the file and the change, then asks `Apply this one? [y/N]`. Anything but `y` skips that change.
- **Each yes goes through the edit path the chat uses** (`editapply.PrepareEditAnywhere`, then `editapply.Apply`), with one backup for the whole apply (`editapply.NewBackupSessionDir`, the backup an unattended run's writes already get).
  - A change whose search text is no longer in the file (the file changed since the run) is refused for that file, and says so. Nothing is written by guesswork.
  - A change outside the project is refused, as an unattended run's always is.
- **A record is applied once.** After an apply, the record says so, and a second apply says what was applied and when.
- **Not in the chat yet.** `/jobs <name>` keeps only reading. Applying from the chat would mean the chat's approval panel showing changes no turn made; that is a separate design, if it is wanted.

**Why a person must say yes to each change.** The run was unattended and the model's text is untrusted. The yes, file by file, is the review that [`SCHEDULER.md`](SCHEDULER.md) rule 1 says nobody gave at 3 a.m.

**Tests.** Each of these fails when its guard is removed: no terminal means nothing applied; `n` or an empty answer skips; a stale search text is refused for its file only; a change outside the project is refused; the backup is made and restores every applied file; a second apply of one record applies nothing; a record edited on disk to add a change outside the project is refused by the same checks.

**For the owner to decide.** SCHEDULER.md said "first, a measure of whether people want it". This is a cheap build (the edit path exists). The question is whether you want it now, or after someone asks for it.

## 2. A notification when a run ends

**Today.** You learn how a run went from the line at the next launch, or from `mochiii jobs`.

**The design.** Opt-in per job, with `mochiii jobs add … --notify`. When a run ends, the job's own process shows one desktop notification, made from fixed words only: the job's name, how the run ended (done, incomplete, stopped before asking the model, skipped) and its cost. **No text from the model or from the project ever goes in it.** A notification is shown with the system's own authority, so a model's words in it could pass for a system message.

| | How, with what is already there | When that is missing |
|---|---|---|
| Linux | `notify-send` (libnotify, part of the usual desktop install), else `gdbus` calling the desktop's notification service | nothing is shown; the launch line still tells you |
| macOS | `osascript -e 'display notification …'`, part of macOS | — |
| Windows | a toast through PowerShell's own Windows APIs, with no module installed | nothing is shown |

- **The program is found once, at `add`, by full path**, never through the run's `PATH`, and its arguments are fixed. The job name and outcome are the only values. They are already restricted to safe characters, and they are escaped again for each system.
- **A notification that fails never fails the run.** It is noted in the record.

**Tests.** Against a fake notifier: the exact arguments on each system; no model text even when the answer holds a newline, a quote or an escape sequence; a missing notifier changes nothing else; off unless `--notify`.

**For the owner to decide.** Whether jobs should notify at all, and whether `--notify` should be offered at `add` (recommended) or be on by default.

## 3. Runs while logged out

**Today.** A job runs only while you are logged in, on every system (the table in [`SCHEDULER.md`](SCHEDULER.md)).

| | What running while logged out takes | Recommendation |
|---|---|---|
| Linux | systemd "linger" for the user (`loginctl enable-linger`), a setting for the whole account: every user service then runs without a login | **Mochiii does not turn it on.** `mochiii jobs add` reads it (`loginctl show-user`, Linger) and says "runs only while you are logged in; `loginctl enable-linger` lets your user services run while you are not". The person decides. Checked on this computer: Linger=no |
| macOS | a LaunchDaemon installed by root, not the user's own agent | **Not offered.** It would need administrator rights, and a root-installed job is outside what a user's tool should set up |
| Windows | a task that runs "whether the user is logged on or not": a stored password, or the S4U logon, which has no network credentials | **Not offered until checked** on a Windows 10 or 11 desktop: S4U keeps no password, but whether a run can reach the provider under it is unmeasured |

**Also unchanged:** the key. A job finds its key where `mochiii connect` stored it. A home folder that is encrypted until login (ecryptfs, fscrypt) cannot be read while logged out, and then the run stops with `error:no_key` before asking anything, as it would today.

**Tests (Linux).** The line shown for Linger=yes, Linger=no, and no `loginctl`; nothing ever runs `enable-linger`, enforced by a source check.

**For the owner to decide.** Whether the Linux line is enough, or you want Mochiii to offer to run `loginctl enable-linger` after a typed yes (not recommended: it changes every user service on the account, not only Mochiii's).

## What each part changes

| Part | Files | Changes no daemon code, no protocol |
|---|---|---|
| 1 | `clients/tui/jobs*.go`, a new `jobsapply.go` | yes |
| 2 | `clients/tui/jobs*.go`, a new `jobsnotify*.go` per system | yes |
| 3 | `clients/tui/jobscli.go`, `jobtimer_systemd.go` | yes |

The rule for files the retrieval eval reads holds: new code goes in new files, and existing documents are edited in place or at their end.
