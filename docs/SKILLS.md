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
for; when the model opens a skill by itself the list is a suggestion. Nothing
in a skill folder is ever run: a script there is text the model can read, and
if it wants to run something it asks, as it always does.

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

**A skill built around scripts only partly works.** Mochiii never runs a
skill's scripts (`scripts/fill.py`, …). The model can read them, and run one
with its own tools under your approval settings, the way it would run any
command; a skill that is instructions alone (a review checklist, a debugging
method, release steps) works fully.

## Elsewhere

- **VS Code** uses the same skills: the daemon lists them and the model opens
  them there too. A project's are used after your yes in the terminal.
- **Headless runs** use yours; the project's only with `--trust-project`.
  `--skill <name>` runs one (not with `--task`). See [HEADLESS.md](HEADLESS.md).
- **Local models** on the compact agent get no skills yet.

## Limits

At most 64 skills in a folder; a `SKILL.md` and each file over 32 KB is used
up to its last whole line; a skill lists at most 32 files. The list in a
question shows at most 32 skills and 6 KB, each description cut at 200
characters; `read_skill` with no name lists them all.
