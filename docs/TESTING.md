# Testing — what runs, where, and how to run it

**Written 2026-12-01 at `a93be0b`**, from the `Makefile`, `.githooks/pre-push` and the
three workflows in `.github/workflows/`. This page says what each check is and how to run
it. *Why* the checks have the shape they do (floors that only rise, tests that must fail
when their guard is removed, audits by execution) is
[`ENGINEERING_METHOD.md`](ENGINEERING_METHOD.md), and this page does not repeat it.

---

## On your machine

Go is pinned (`go.work` names the version, and `scripts/go-toolchain-pinned.sh` checks
every place that repeats it). The modules are `daemon`, `editapply`, `proxy`, `helper`,
`protocol` and `clients/tui`. The linters need `~/go/bin` on `PATH`;
`scripts/install-tools.sh` installs them at the versions pinned in
`scripts/tool-pins.txt`, the same list CI uses.

| Command | What it runs | When |
|---|---|---|
| `make test` | `go test -count=1 ./...` in every module | while working |
| `make race` | the same with `-race`; it stops at the first module that fails, and `clients/tui` runs last | before pushing |
| `make lint` | staticcheck, ineffassign and bodyclose (`scripts/lint.sh`) | before pushing |
| `make check` | every gate below; prints `check: all gates green` | before opening a pull request |
| `make hooks` | points `core.hooksPath` at `.githooks/`, so the pre-push hook runs | once per clone |
| `make eval` | the three retrieval evals (`TestEvalRetrievalQuality`, `TestRerankEvalRetrievalRanking`, `TestTokenEfficiencyEval`); they need the embedding model, and the run may take up to 40 minutes | when retrieval changes |

### `make check`, gate by gate

| Gate | Checks |
|---|---|
| `hookcheck` | the tracked hooks are the ones git runs |
| `fmt` | gofmt, every module |
| `vet` | go vet, including the `eval`, `warnscan` and `trace` build tags, so code that runs only nightly still compiles |
| `crossvet` | go vet for Windows and macOS |
| `standalone` | each module builds outside the workspace, for Linux and Windows |
| `race` | `go test -race`, every module |
| `trace-test` | the traced tests (`-tags trace`) |
| `lint` | as `make lint` |
| `ratchet` | per-package coverage floors, which only rise (`scripts/coverage-floors.txt`) |
| `ledger` | code that only a subprocess runs is still covered (`scripts/subprocess-coverage-ledger.sh`) |
| `errcheck` | the count of unchecked errors stays under its ceiling |
| `evalguard` | no committed file quotes a retrieval-eval question, the eval's answers still resolve, and the eval scripts pass their self-tests |
| `fuzzguard` | the fuzz gate's own classifier (the full fuzz run is CI's) |
| `supplychain` | release guards, pinned GitHub Actions and Go toolchain, `go mod tidy` clean, govulncheck |
| `webview` | the VS Code package, its webview, and the extension's install path |
| `docs` | links resolve, every document is in [`README.md`](README.md), code references resolve, and the registers agree with each other |
| `debtmarkers` | no TODO, FIXME, HACK or XXX in non-test Go code |
| `targetparity` | the release targets agree in all five places that list them (`scripts/release-targets.txt` is the source) |
| `parity` | `make check` and CI still check the same things, and every difference has a reason |
| `reach` | every local branch has been delivered somewhere (it fails on a new branch until it is pushed) |

Run a long `make check` so that a closed session or a closed laptop lid cannot cut it
short. A detached systemd user unit survives the first; `systemd-inhibit` stops the
second. Do not run it under `nohup`: a terminal-client test of hangup handling fails
when SIGHUP is ignored.

### The pre-push hook

`.githooks/pre-push` runs build, gofmt, vet and `go test -race` across all six modules,
plus three sub-second checks nothing else enforces: doc links, the cross-register claims,
and action pinning. Expect several minutes. It clears git's environment before running
anything, so the tests it starts cannot reach the shared repository when you push from a
linked worktree (they did once, on 2026-10-16).

## In CI

| Workflow | Runs on | Jobs |
|---|---|---|
| `gates.yml` | every push and pull request | **`offline gates`**, `corpus holds no answer key`, `builds outside the workspace` |
| `build.yml` | every push **that changes more than markdown**, every pull request to `main`, and a schedule | Go tests per module, lint, fuzz, `cross` (the tests on Windows and macOS), govulncheck, the VS Code extension, the proxy image, then **`all checks pass`**, which fails if any of them did not pass. A pull request runs every job on the merge result; only that run's check is called `all checks pass` (a push run's is `all checks pass (push)`) |
| `retrieval-eval.yml` | every pull request to `main`, every push, and Monday mornings | `locate eval scope`, then the locate eval in one of two roles (below) |

**What `main` requires before a merge:** a pull request, one approval, and four green
checks: `offline gates` and the three daemon jobs `go (daemon, race 1/2)`,
`go (daemon, race 2/2)` and `go (daemon, coverage)`. `all checks pass` covers those
three and every other `build.yml` job, so requiring it instead of them is the owner's
ruleset change to make. Read the live rules with
`gh api repos/Rav-2007/codeterminal-core/rules/branches/main`; they can change without a
commit.

**The locate eval's two roles.** `scripts/eval-scope.sh` decides from the files a change
touches. A change to the code that decides what search finds (the list is
`scripts/retrieval-paths.txt`) runs the eval as a **required gate**: it fails on a net
loss of questions against the base (`scripts/eval-delta.sh`). Any other change runs it as
**advisory**: it measures and lists what the change cost, without blocking. Either way,
read the `EVALTREND` line in CI's log rather than a laptop's number, because the two can
score differently.

**Only CI runs the Windows and macOS tests.** Line endings, `filepath.Join`, Windows' short
temp paths and macOS's `/tmp` → `/private/tmp` are caught there and nowhere else, so a
change is not done until `cross` is green.

## Evals that measure the agent

| Eval | Needs | Where it runs | Results |
|---|---|---|---|
| Retrieval: can search find the code a question is about | the embedding model; no provider | CI (the locate eval) and `make eval` | [`RETRIEVAL_EVAL_TREND.md`](RETRIEVAL_EVAL_TREND.md) |
| Task success: the real agent loop on fixture projects, graded by hidden tests, with no model judge (`TestTaskSuccess`, `daemon/tasksuccess_eval_test.go`) | a model key; **it spends money** | by hand | [`AGENT_WORKFLOW_EVAL.md`](AGENT_WORKFLOW_EVAL.md) |
| Real repositories: fixes from real projects (`scripts/realrepo/`) | a model key; **it spends money** | by hand | `scripts/realrepo/README.md` |

The task-success eval is run as its file's header shows:

```bash
go test -tags eval -run TestTaskSuccess -v -timeout 90m .
```

from `daemon/`, with `MOCHIII_API_BASE` and `MOCHIII_API_KEY` set. Its knobs
(`TASK_EVAL_TRIALS`, `TASK_EVAL_ONLY`, `TASK_EVAL_TIER`, `TASK_EVAL_MAX_USD` and more) are
listed in the same header. `TestTaskFixturesAreValid` needs no model: it checks that each
fixture fails untouched and passes with its reference solution, so no task can be passed
by doing nothing.

**Before any paid run:** write the rule that decides the result down first (the eval
document's pre-registered rules), check the key's remaining limit, and get the owner's
yes. The owner's key pays.

## Testing the real program

Unit tests miss what only the running binaries show. Before a change to the daemon or the
terminal client is called done:

- **End to end with a scripted model.** `daemon/agente2e_test.go` runs the real daemon
  against a scripted provider. A scripted provider on loopback counts as a *local* model,
  which changes the tool menu, so the end-to-end tests listen on the machine's LAN address
  instead (`e2eModelIP`).
- **The terminal client in a real terminal.** `clients/tui` has pseudo-terminal tests
  (`*_pty_test.go`). For a manual check, run the built binary in a pty with a scratch
  `HOME` and a short `XDG_RUNTIME_DIR`, never in your own home, where a test can overwrite
  a saved key.
- **From the owner's own state** last: a feature that works only on a clean first run is
  not done.

## When a change adds a guard

Every guard gets a test that fails when the guard is removed. Remove it in a copy of the
tree or with `go test -overlay`, never by editing the working tree, and record the result
in the pull request: which test failed for each removal, and that the restored code passes.
