# Skills: procedures Mochiii follows when a task matches

A skill is a short Markdown procedure you write once: how your team cuts a
release, writes a migration, reviews a change. Mochiii tells the model which
skills exist and what each is for, and the model opens one when a request
matches. Nothing about a skill is in a question until it is needed.

The format is Claude Code's, so the same folders work in both.

## Where they live

| | |
|---|---|
| `~/.mochiii/skills/<name>/SKILL.md` | yours, in every project |
| `<project>/.mochiii/skills/<name>/SKILL.md` | the project's, committed with it |

A skill is its folder. Other files in the folder (`reference.md`,
`examples/…`) are references the model can open as text.

```markdown
---
name: release-notes
description: Write release notes from the git log since the last tag.
allowed-tools: read_file, grep, sandbox_exec
---
1. Find the last tag and list the commits since it.
2. Group them by area; leave out merge commits.
3. Write one line per user-visible change, newest first.
```

- `name` is the folder's name: lowercase letters, digits and `-`.
- `description` is required: it is what the model reads to decide when to use
  the skill, so say *when*, not only *what*.
- `allowed-tools` is optional; see below. Claude Code's names (`Read`, `Grep`,
  `Glob`, `Edit`, `Bash`, `WebFetch` …) are read as Mochiii's.
- Every other key (`model`, `permissions`, hooks …) is ignored, and `/skills`
  says so.

## Using them

- **The model chooses.** Every question carries the list of skills (name and
  description). When a request matches one, the model opens it with
  `read_skill` and follows it. You see a `● Skill release-notes` line.
- **You choose.** `/skills release-notes for the changes since v1.2` runs that
  skill for the request: it is put beside your question, and if it has
  `allowed-tools`, the turn has only those tools. That is the only time a skill
  takes tools away.

## A skill can only narrow

No skill gives Mochiii a tool, a model, an approval or a limit it did not
have. `allowed-tools` takes tools away, and only in a turn you ran the skill
for; when the model opens a skill by itself the list is a suggestion. The one
thing a skill adds is its own scripts, below: run only when you say yes to that
run, in a sandbox without network.

## A project's skills

They come with a clone, so they wait for the same answer as the project's
`MOCHIII.md` and commands: Mochiii asks once per project ("Use this project's
skills? y yes · v view · n no"), and `v` shows them first. A skill added or
changed after your yes is said once ("This project's skills changed since you
last saw them …"). Yours are always used, and one of yours keeps a name a
project's also uses.

The agent cannot list, read or write `.mochiii/` with any other tool, so a
planted instruction cannot leave a skill behind.

## The terminal command

```text
/skills                          # yours and this project's, what each narrows to, and what was ignored
/skills <name> <request>         # run one for this request
/skills new release-notes        # a project skill to fill in (--mine: one of yours)
/skills add <github link>        # fetch a skill, show it, add it on your yes (--mine: to yours)
/skills import                   # copy this project's .claude/skills/ here (--mine: your ~/.claude/skills/ into yours)
/skills share                    # let git see .mochiii/skills/ (the rest of .mochiii/ stays ignored)
```

## Skills others wrote

Skills shared on GitHub (Anthropic's, and the collections that list them) are
in the same format, so they work here. Two ways to bring one in:

- **`/skills add <link>`**, with the link of the folder that holds the
  `SKILL.md` (`https://github.com/owner/repo/tree/main/skills/pdf`). Mochiii
  fetches it and shows you the whole `SKILL.md`, what in its front matter is
  ignored, its other files, and which of those are scripts. Nothing is written
  until you say `y`, and never over a skill that is there. Without `--mine` it
  joins the project's skills; with `--mine` it is yours, used in every project
  without a question, so read it first. A link to a folder without a
  `SKILL.md` (a whole collection) lists its folders to add one from. Only
  public github.com links; GitHub allows 60 listings an hour without an
  account, and a skill takes one per folder.
- **`/skills import --mine`** copies the skills you already use in Claude Code
  (`~/.claude/skills/`) into yours; `/skills import` copies a project's
  `.claude/skills/`.

## Skills from your own finished tasks

When a long task (`/fix`, `/debug`, `/refactor`, `/hunt`, `/task`) finished
with a passing check and you kept at least one of its changes at the review,
the terminal asks once: *Save how task … was done as a skill?* A yes makes one
model call, on your provider and within your spending limits, that writes a
`SKILL.md` from the task's record. You see it the way `/skills add` shows a
skill, and it is written to `~/.mochiii/skills/` only on a second yes, never
over a skill that is there. A proposed skill is only text: its name, when it
applies and the procedure. Any other key the model writes is dropped, and no
script is ever proposed. `/task skill [id]` asks for one later. Headless runs
never propose one.

## Skills with scripts

A skill can carry scripts for its job's deterministic part: the team's checker,
a converter, a checksum. Done by a script it takes one step, and it is done the
same way every time; done by the model it takes many steps, or cannot be done
at all when the rule lives only in the script.

- **What runs.** A skill's `.py` (with `python3`), `.js` and `.mjs` (with
  `node`) and `.sh` (with `bash`) files of at most 32 KB. Mochiii chooses the
  program from the ending, never from the script's first line or its mode. The
  list of skills marks one that has scripts (`- seal (yours; scripts): …`), and
  `read_skill` names them.
- **How.** The model calls `run_skill_script` with the skill, the script and its
  arguments. You are asked every time, as for any command ("Run the skill
  seal's script scripts/seal.py (in a sandbox without network) with:
  gateway/staging.conf ?"); a yes for the turn covers only those exact
  arguments, and auto-approve always asks. Headless runs need `--allow run`.
- **Where.** In a sandbox WITHOUT NETWORK, in the turn's private copy of the
  project: what it changes, and new text files it makes (at most 16 a turn),
  are offered for review with the rest of the turn, named as the script's. The
  skill's folder is copied for the run and is read-only to it; its HOME is its
  own and empty; Mochiii's keys are never passed to it.
- **Only where Mochiii can sandbox it**: Linux with bubblewrap (`bwrap`). On
  macOS, Windows, or Linux without bubblewrap the scripts do not run, and
  `read_skill` says why; the rest of the skill still works.
- **What it can use.** The machine's own `python3`, `node` or `bash`, their
  standard libraries, and the project. Not your own packages (`pip install
  --user`), and not the network, so a script that needs either fails.
- A project's scripts run only after your yes to the project, like the rest of
  its skills, and a script changed after that yes is reported like a changed
  `SKILL.md`.

**Write skills that are specific.** A skill earns its place with what the model
cannot know or look up: your project's names, numbers and conventions, the
exact commands, the order of the steps, and a script for the part that must be
exact. General advice the model already follows ("find the root cause first")
was measured to change nothing ([`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md),
Round 7).

Specific skills were measured to work (Round 8). On six tasks that needed a
team's private rules or a script, the model opened the right skill unprompted
in 12 of 12 trials, ran the script in every trial that had one, and passed 10
of 12; without the skills it passed none. Its one failure with the right skill
open was a finance rule it restated correctly and then coded wrong. Where a rule
comes down to arithmetic, ship a script that does it, or a worked example the
skill says to check.

## Elsewhere

- **VS Code** uses the same skills: the daemon lists them and the model opens
  them there too. A project's are used after your yes in the terminal.
- **Headless runs** use yours; the project's only with `--trust-project`.
  `--skill <name>` runs one (not with `--task`). See [HEADLESS.md](HEADLESS.md).
- **Local models** on the compact agent get no skills yet.

## Limits

At most 64 skills in a folder; a `SKILL.md` and each file over 32 KB is used
up to its last whole line (a script over 32 KB is never run); a skill lists at
most 32 files. A script gets at most 32 arguments of 1,024 characters each. The list in a
question shows at most 32 skills and 6 KB, each description cut at 200
characters; `read_skill` with no name lists them all.

## Python and Node in a skill's own steps

Many skills say to write a few lines of Python of their own: read a PDF's form
fields, convert a table. `run_skill_script` runs only the scripts a skill ships,
so those lines go to `sandbox_exec`, which runs build and test programs only.

So when a skill in use has a `.py` script, `python3` joins `sandbox_exec`'s
programs; a `.js` or `.mjs` script adds `node`. In use means one of yours, or one
of the project's after your yes to the project. The same rules as any other
extra program apply (`mcp.builtin.extra_programs` in
[REFERENCE.md](REFERENCE.md)):

- **Only where commands are sandboxed** (Linux with bubblewrap): no network, the
  turn's private copy of the project, and Mochiii's keys never passed. Elsewhere
  `python3` is refused with the reason.
- **Asked every time**, as for any command.
- **Not `bash`**, though a skill's `.sh` runs with it: `sandbox_exec` is not a
  shell, and `bash -c` would make it one.
- **What it can import** is what the machine's `python3` has: the standard library
  and packages installed for the whole system, not `pip install --user` ones.
