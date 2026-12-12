#!/usr/bin/env bash
#
# gate-parity.sh — `make check` and CI must not silently disagree about what is checked.
#
# WHY THIS EXISTS
#
# On 2026-09-09 four CI failures were diagnosed one at a time. Three of them
# (gofmt, crossvet, race) were ALREADY in `make check` and had simply not been
# run. The fourth was a gate that could not run at all. Underneath both sat a
# structural fact nobody had named: `make check` and .github/workflows/*.yml are
# TWO INDEPENDENTLY MAINTAINED ENUMERATIONS of what to check, and nothing
# compared them.
#
# That is R1.16's exact form -- "a gate whose expected set is derived from the
# list it validates" -- for the sixth time in this repository. debt-markers.sh
# ran only in CI with no make target, so it could not be run before pushing;
# supply-chain.sh the same; the coverage ratchet's vanished-floor sweep ran only
# locally, so it could not gate a merge. None of those were decisions. They were
# drift, and each was invisible from either side alone.
#
# WHY NOT JUST RUN `make check` IN CI
#
# Considered and rejected, and the reasons are worth keeping because "CI should
# run the same command" sounds obviously right:
#
#   - CI is a MATRIX. Six modules run in parallel with per-module attribution.
#     `make check` is serial and whole-repo, so running it per matrix job would
#     do everything six times and lose the attribution that makes a red job
#     readable.
#   - CI has runners a laptop does not: windows-latest, macos-latest, a docker
#     daemon, a VS Code Extension Development Host.
#   - `hookcheck` asserts the DEVELOPER's core.hooksPath. On a runner it is
#     meaningless -- it would be a check that passes by being irrelevant.
#   - Some exclusions are costed decisions: macOS bills at 10x, fuzzing takes
#     minutes, the retrieval eval downloads a model.
#
# So full parity is the wrong target. An ENUMERATED, CODE-STATED difference is
# acceptable; an undocumented one is not. This gate is the difference between
# the two.
#
# HOW IT AVOIDS BEING THE CLASS IT FIXES
#
# The two sides are DERIVED, never hand-listed:
#   local — `make -n check`, the actual dry-run expansion of the real target
#   ci    — every scripts/*.sh named in .github/workflows/
#
# AND SINCE 2026-09-20, THE SAME FOR MAKEFILE TARGETS, because the version above
# could not see its own blind spot. It enumerated scripts/*.sh. `make standalone`
# and `make crossvet` are Makefile RECIPES, not scripts, so both ran in
# `make check` and in no workflow at all and this gate reported "26 script(s)
# accounted for" with no asymmetry -- while the gate written on 2026-09-17 to
# catch the defect that had just reached main was running nowhere that could
# block a merge. That is the enumerated-scope class, inside the gate whose whole
# purpose is catching enumerated scope, which makes it R1.16's shape for the
# eighth time and the first time inside R1.16's own remedy.
#
#   targets     — the PREREQUISITES OF `check:`, read out of the Makefile
#   ci targets  — every `run: make <target>` in .github/workflows/
#
# A target may also be 'covered': it runs no recipe of its own beyond scripts
# that the script manifest already places in CI. That is VERIFIED, not asserted
# -- every script the target expands to must actually be in the CI set, or the
# claim is red.
#
# The manifest below records only the EXPECTED RELATIONSHIP, and it is checked
# in both directions:
#
#   (a) a script that exists but has no manifest entry            -> RED
#   (b) a manifest entry naming a script that no longer exists    -> RED
#   (c) observed side != manifest side                            -> RED
#
# (b) is the anti-R1.16 property and the reason this is not just another list.
# Deleting a check from either side leaves its manifest entry pointing at
# nothing, or moves it to a side the manifest does not expect, and both are red.
# A gate that can only detect ADDITIONS is the exact defect being fixed here.

set -uo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

# --- the manifest: expected state, with a reason for every asymmetry ----------
#
# STATES (M5 -- two states meaning different things never share a phrase):
#   both      in `make check` AND in a workflow
#   local     in `make check` only, deliberately
#   ci        in a workflow only, deliberately
#   manual    in NEITHER: a make target or tool run on purpose, not a gate
#   lib       in NEITHER because it is SOURCED, not executed. Distinct from
#             'manual' on purpose (M5): "nobody runs it as a gate" and "it is
#             not a program" are different facts and must not share a phrase.
#
# A blank reason is not allowed for local/ci/manual.
manifest() {
  cat <<'MANIFEST'
actions-pinned.sh|both|
coverage-ratchet.sh|both|
subprocess-coverage-ledger.sh|local|The ledger it enforces can only be judged where the sandbox actually runs. On a runner where bwrap cannot unshare, the sandbox tests skip and EVERY function in those files reads 0.0%, so the comparison has nothing to say and the gate would pass by being irrelevant -- the same failure reach.sh is local for. Its own sentinel check reports NOT RUN in exactly that case rather than pretending to have looked, so running it in CI would add a step that is either silent or misleading. The blind spot it guards is a property of execve in the helper, which is identical on every host, so one place that judges it honestly is enough.
docs-claims.sh|both|
docs-coderefs.sh|both|
docs-index.sh|both|
docs-links.sh|both|
errcheck-ceiling.sh|both|
go-toolchain-pinned.sh|both|
lint.sh|both|
release-signing-guard.sh|both|
release-branch-guard.sh|both|
release-version-guard.sh|both|
eval-delta.sh|both|
eval-scope.sh|both|
target-parity.sh|both|
debt-markers.sh|both|
supply-chain.sh|both|
govulncheck.sh|local|CI runs govulncheck inline per module instead. Deliberate and NOT a duplicate: the script's own header records why -- CI installs whatever 1.25.x resolves to and finds nothing, while the same commit scanned on a developer machine sitting exactly on the toolchain floor found TEN reachable stdlib vulnerabilities. The two scan different standard libraries and both answers are wanted.
fuzz.sh|both|TWO INVOCATIONS, and the costed decision only ever covered one of them. The fuzz RUN is CI-only: 30s per target across 19 targets is too slow for the gate people run before every push, and a gate they route around is worse than one that runs in CI -- `make fuzz` exists for running it deliberately. Its CLASSIFIER is a different thing: `fuzz.sh --self-test` is pure shell over recorded outputs, costs milliseconds, and runs in BOTH as `make fuzzguard` and a gates.yml step. It has to be a self-test rather than a run, because the outcome it classifies is a Go coordinator race that fires intermittently -- a green fuzz job means the race did not fire, not that the handling is right.
macos-sign-and-notarize.sh|manual|NOT WIRED TO ANYTHING as of 2026-09-17, when darwin-arm64 left scripts/release-targets.txt and release.yml's Sign & Notarize step went with it. KEPT, and the reason is not sentiment: 16 of release-signing-guard.sh's self-test arms EXECUTE this script to prove it writes UNSIGNED-<target> markers on all three reachable no-credential paths, and those arms run in both places. So its logic is still gated even though the script itself is no longer a gate -- which is exactly the state `manual` exists to name. Returns to `ci` when a target is classified `required` again.
reach.sh|local|In `make check` and deliberately NOT in CI, and the reason is not cost. A CI runner's clone has no local branches, so checks 1 and 2 would examine nothing and pass by being irrelevant -- the exact failure hookcheck's exclusion names, and a gate that passes by being irrelevant is worse than no gate. The person who has an undelivered fix is at a terminal. It was `manual` for one commit while its ten findings were unresolved; each now carries an allowlist entry with a reason and a trigger, so it is green on facts rather than on silence.
soak.sh|manual|A 30-minute sustained-load run. `make soak` exists; it is a measurement, not a gate.
sigterm-drill.sh|manual|`make drill`. Drives real signals at a real daemon; deliberate, not per-push.
agent-cost-bench.sh|manual|Benchmark. Costs real model tokens.
latency-bench.sh|manual|Benchmark. Reports numbers, asserts nothing.
fetch-eval-repos.sh|manual|Fetches the four pinned outside repositories TestExternalRepoRetrieval scores against (daemon/testdata/evalrepos/repos.txt). A setup step for a manual eval that is in no gate yet; it reaches the network and checks nothing itself.
wire-drill.sh|manual|Diagnostic for the wire protocol, run by hand when something is wrong.
gate-parity.sh|both|
dco.sh|ci|It checks the commits a pull request adds, so it needs the pull request's base and head, and only .github/workflows/dco.yml has them. In `make check` there is no pull request to check, and every branch made before 2026-10-25 would fail on commits written before the rule existed. It is ADVISORY there too (continue-on-error until the repository variable DCO_ENFORCE is "true"). The header of dco.yml says what has to happen before it can be required.
install-tools.sh|ci|Installs the pinned analysis tools. CI runs it; locally `make check` does not, because it would reinstall four binaries on every gate run. scripts/lint.sh CHECKS the versions instead and prints this script as the remedy.
toolpins.sh|lib|Sourced by lint.sh, errcheck-ceiling.sh and govulncheck.sh to read scripts/tool-pins.txt. Not executable as a gate and has no exit status of its own.
MANIFEST
}

# --- the target manifest: the same question, asked of Makefile recipes --------
#
# STATES:
#   both      the target itself is named in a workflow `run: make <target>`
#   covered   the target expands ONLY to scripts the manifest above puts in CI,
#             so the INVARIANT gates a merge even though the target name does
#             not. Verified against the script CI set, never taken on trust.
#   mixed     SOME of its scripts are in CI and the rest are declared 'local'
#             in the script manifest above, each with its own reason there. The
#             reason here must name which. Added 2026-09-20 because the first
#             version of this check declared `make supplychain` 'covered' and
#             the check refused it: govulncheck.sh is local-only on purpose.
#             Widening 'covered' to accept that would have made 'covered' mean
#             nothing, since every script is in the manifest by construction.
#   local     in `make check` and nowhere else, deliberately, with a reason.
#
# 'covered' and 'both' are kept apart on purpose (M5): "the invariant runs in CI"
# and "this target runs in CI" are different facts and must not share a phrase.
target_manifest() {
  cat <<'TARGETS'
crossvet|both|
standalone|both|
docs|covered|
lint|covered|
ratchet|covered|
ledger|local|Its one script, subprocess-coverage-ledger.sh, is declared local in the script manifest above with the full reason: the blind spot it guards can only be judged on a host where the sandbox really runs, and on a CI runner that cannot unshare it would pass by being irrelevant.
errcheck|covered|
fuzzguard|covered|
supplychain|mixed|govulncheck.sh is local-only by its own entry in the script manifest above -- CI runs govulncheck inline per module instead. Every other script this target runs is in CI.
debtmarkers|covered|
targetparity|covered|
parity|covered|
fmt|local|CI checks formatting inside build.yml's lint job rather than by this target; the target is the developer-facing spelling of the same invariant.
vet|local|CI runs `go vet ./...` per module in build.yml's go and cross jobs, which is strictly more coverage than this target; the target exists so a developer gets it before pushing.
trace-test|both|
race|local|CI runs `go test -race` per module in build.yml's go job. Same invariant, per-module rather than whole-tree, so the target name never appears in a workflow.
hookcheck|local|It verifies that this clone's git hooks are installed. There are no hooks on a CI runner and nothing for it to assert there; running it in CI would be a check that cannot fail.
evalguard|covered|Its two scripts, eval-delta.sh and eval-scope.sh, run their self-tests in gates.yml's offline gates. The two eval-guard tests it runs inline are asserted directly in gates.yml's `corpus holds no answer key` job, by running the tests rather than the target.
webview|local|It checks the VS Code webview bundle; build.yml's `vscode extension` job builds and tests the extension itself, which subsumes it.
reach|local|In `make check` and deliberately NOT in CI -- a CI runner's clone has no local branches, so its checks would examine almost nothing. The scripts/reach.sh entry above carries the full reason.
TARGETS
}

# --- --what-ci-adds: the banner `make check` prints when it finishes ----------
#
# THE DURABLE ANSWER TO "IT WAS COVERED AND NOBODY RAN IT". Three of the four CI
# failures on 2026-09-09 were already in `make check`; the developer ran a
# subset. The other half of that problem is the opposite: finishing `make check`
# green and not knowing what it did NOT cover. A line at the moment it matters
# beats a document nobody opens -- the same reasoning as the platform-coverage
# banner, which exists because `go test` prints "ok" for files it never built.
#
# The SCRIPT half is derived from the manifest below, so a gate that moves to
# CI-only starts appearing here with no edit. The CAPABILITY half cannot be
# derived -- "this laptop has no Windows runner" is not written anywhere in the
# repo -- and is listed, with that limitation stated rather than hidden.
if [ "${1:-}" = "--what-ci-adds" ]; then
  echo ""
  echo "make check is green. CI STILL CHECKS THINGS THIS RUN DID NOT:"
  echo ""
  echo "  Steps and gates that run only in CI (derived from this script's manifest):"
  manifest | while IFS='|' read -r name want why; do
    [ "${want:-}" = "ci" ] || continue
    echo "    $name"
    echo "        ${why%%.*}."
  done
  echo ""
  echo "  Capabilities a developer machine does not have (NOT derived -- see above):"
  echo "    real Windows and macOS    cross (windows-latest, macos-latest) BUILDS, VETS and RUNS"
  echo "    execution                 the tests for five modules including helper. \`make crossvet\`"
  echo "                              only COMPILES, and \`make standalone\` only builds."
  echo "                              Every runtime platform defect is invisible on this"
  echo "                              machine, by construction."
  echo "    the VS Code extension     tsc + a real Extension Development Host."
  echo "    the proxy container       docker build."
  echo "    the locate eval           retrieval-eval.yml, with the real model, on pull"
  echo "                              requests and on main (its header says what blocks)."
  echo "                              \`make eval\` runs it here, slowly; \`make check\` never does."
  echo "    the 2000-turn soak        run unraced at full length in CI; the local"
  echo "                              gate runs the reduced raced version."
  echo ""
  echo "  Nothing above is a reason not to push. It is what a green local run does"
  echo "  NOT promise, stated where it is cheap to act on."
  exit 0
fi

# --- derive the two sides, never hand-list them -------------------------------

local_set="$(make -n check 2>/dev/null | grep -oE "scripts/[a-z0-9-]+\.sh" | sed 's|scripts/||' | sort -u)"
ci_set="$(grep -rhoE "scripts/[a-z0-9-]+\.sh" .github/workflows/ 2>/dev/null | sed 's|scripts/||' | sort -u)"
all_set="$(ls scripts/*.sh 2>/dev/null | sed 's|scripts/||' | sort -u)"

# VACUITY FLOORS. Each of these has a failure mode that would otherwise report
# perfect agreement: `make -n` failing leaves local_set empty and every `both`
# entry then reads as "moved to ci"; a renamed workflow directory does the same
# from the other side. An empty comparison is not a passing comparison.
fail=0
if [ -z "$local_set" ]; then
  echo "gate-parity: \`make -n check\` produced no script invocations -- refusing to compare nothing." >&2
  echo "             This is a broken derivation, not agreement." >&2
  exit 2
fi
if [ -z "$ci_set" ]; then
  echo "gate-parity: no scripts/*.sh found in .github/workflows/ -- refusing to compare nothing." >&2
  exit 2
fi
if [ -z "$all_set" ]; then
  echo "gate-parity: scripts/ contains no .sh files -- refusing to compare nothing." >&2
  exit 2
fi

in_set() { printf '%s\n' "$2" | grep -qxF "$1"; }

# --- (a) every script that exists must be accounted for -----------------------

declare -A expect reason
while IFS='|' read -r name want why; do
  [ -z "${name:-}" ] && continue
  expect["$name"]="$want"
  reason["$name"]="$why"
done < <(manifest)

for s in $all_set; do
  if [ -z "${expect[$s]:-}" ]; then
    echo "FAIL  $s exists in scripts/ but has no entry in gate-parity.sh's manifest." >&2
    echo "      Add one: both | local <reason> | ci <reason> | manual <reason>." >&2
    echo "      A new check that nobody decided the placement of is how the two sides drifted." >&2
    fail=1
  fi
done

# --- (b) THE ANTI-R1.16 CHECK: a manifest entry for a script that is gone -----

for s in "${!expect[@]}"; do
  if ! in_set "$s" "$all_set"; then
    echo "FAIL  the manifest lists $s, which no longer exists in scripts/." >&2
    echo "      Either the script was deleted and its entry was not, or it was renamed." >&2
    echo "      This is the check that makes this gate able to see a DELETION -- a list that" >&2
    echo "      only detects additions is the defect this file was written to fix." >&2
    fail=1
  fi
done

# --- (c) observed side must equal the declared side ---------------------------

for s in $all_set; do
  want="${expect[$s]:-}"
  [ -z "$want" ] && continue

  in_local=no; in_ci=no
  in_set "$s" "$local_set" && in_local=yes
  in_set "$s" "$ci_set" && in_ci=yes

  case "$in_local/$in_ci" in
    yes/yes) got=both ;;
    yes/no)  got=local ;;
    no/yes)  got=ci ;;
    no/no)   got=manual; [ "$want" = "lib" ] && got=lib ;;
  esac

  if [ "$got" != "$want" ]; then
    echo "FAIL  $s is declared '$want' but is actually '$got'" >&2
    echo "        make check: $in_local        workflows: $in_ci" >&2
    case "$want/$got" in
      both/ci)     echo "      It left \`make check\`. A developer can no longer run it before pushing." >&2 ;;
      both/local)  echo "      It left CI. It can no longer gate a merge." >&2 ;;
      both/manual) echo "      It left BOTH sides and is now running nowhere." >&2 ;;
      */both)      echo "      It gained a side. If that is intended, change the manifest to 'both'." >&2 ;;
      *)           echo "      Update the manifest if this is intended, and say why." >&2 ;;
    esac
    fail=1
  fi

  # A reason is mandatory for every asymmetry. "It is ci-only" without a reason
  # is the undocumented difference this gate exists to prevent.
  if [ "$want" != "both" ] && [ -z "${reason[$s]:-}" ]; then
    echo "FAIL  $s is declared '$want' with no reason. An asymmetry without a stated reason is drift." >&2
    fail=1
  fi
done

# --- THE SAME THREE CHECKS, FOR MAKEFILE TARGETS ------------------------------

# DERIVED, not listed: the prerequisites of the real `check` target.
all_targets="$(awk '/^check:/{sub(/^check:[[:space:]]*/,""); print; exit}' Makefile \
  | tr ' ' '\n' | grep -v '^$' | sort -u)"
# DERIVED: only an actual `run: make <target>`, never a word in a comment.
ci_targets="$(grep -rhoE 'run: *make +[a-z][a-z0-9-]*' .github/workflows/ 2>/dev/null \
  | sed -E 's/.*make +//' | sort -u)"

if [ -z "$all_targets" ]; then
  echo "gate-parity: could not read \`check\`'s prerequisites from the Makefile -- refusing to compare nothing." >&2
  echo "             This is a broken derivation, not agreement." >&2
  exit 2
fi

declare -A texpect treason
while IFS='|' read -r name want why; do
  [ -z "${name:-}" ] && continue
  texpect["$name"]="$want"
  treason["$name"]="$why"
done < <(target_manifest)

# (a) every prerequisite of `check` must be accounted for.
for t in $all_targets; do
  if [ -z "${texpect[$t]:-}" ]; then
    echo "FAIL  \`make $t\` is a prerequisite of \`check\` but has no entry in gate-parity.sh's target manifest." >&2
    echo "      Add one: both | covered | local <reason>." >&2
    echo "      A gate added to \`make check\` and nowhere else is exactly how standalone and" >&2
    echo "      crossvet ran on one developer's machine for three days." >&2
    fail=1
  fi
done

# (b) THE ANTI-R1.16 CHECK, for targets: an entry for something `check` no
#     longer runs. Removing a gate from `check` must be as red as adding one.
for t in "${!texpect[@]}"; do
  if ! in_set "$t" "$all_targets"; then
    echo "FAIL  the target manifest lists \`make $t\`, which \`check\` no longer depends on." >&2
    echo "      Either the target left \`check\` and its entry did not, or it was renamed." >&2
    fail=1
  fi
done

# (c) observed must equal declared -- and 'covered' is VERIFIED, not believed.
for t in $all_targets; do
  want="${texpect[$t]:-}"
  [ -z "$want" ] && continue

  t_in_ci=no
  in_set "$t" "$ci_targets" && t_in_ci=yes

  if [ "$want" = "both" ]; then
    if [ "$t_in_ci" = "no" ]; then
      echo "FAIL  \`make $t\` is declared 'both' but no workflow runs it." >&2
      echo "      It left CI. It can no longer gate a merge." >&2
      fail=1
    fi
    continue
  fi

  if [ "$t_in_ci" = "yes" ]; then
    echo "FAIL  \`make $t\` is declared '$want' but a workflow runs it. Change the manifest to 'both'." >&2
    fail=1
    continue
  fi

  if [ "$want" = "covered" ]; then
    # The claim is that this target's invariants reach CI through scripts the
    # manifest above already places there. Check every one of them.
    t_scripts="$(make -n "$t" 2>/dev/null | grep -oE "scripts/[a-z0-9-]+\.sh" | sed 's|scripts/||' | sort -u)"
    if [ -z "$t_scripts" ]; then
      echo "FAIL  \`make $t\` is declared 'covered' but expands to no scripts at all," >&2
      echo "      so there is nothing for the claim to be true of. It is 'local' with a reason," >&2
      echo "      or it belongs in CI." >&2
      fail=1
    fi
    for ts in $t_scripts; do
      if ! in_set "$ts" "$ci_set"; then
        echo "FAIL  \`make $t\` is declared 'covered', but it runs scripts/$ts, which no workflow runs." >&2
        echo "      'covered' means the INVARIANT gates a merge. This one does not." >&2
        fail=1
      fi
    done
    continue
  fi

  if [ "$want" = "mixed" ]; then
    t_scripts="$(make -n "$t" 2>/dev/null | grep -oE "scripts/[a-z0-9-]+\\.sh" | sed 's|scripts/||' | sort -u)"
    any_ci=no
    for ts in $t_scripts; do
      if in_set "$ts" "$ci_set"; then any_ci=yes; continue; fi
      # Not in CI: the script manifest must already declare it local, with a reason.
      case "${expect[$ts]:-}" in
        local) [ -n "${reason[$ts]:-}" ] || { echo "FAIL  \`make $t\` is 'mixed' and scripts/$ts is 'local' with no reason." >&2; fail=1; } ;;
        *)     echo "FAIL  \`make $t\` is declared 'mixed', but scripts/$ts is neither in CI nor declared 'local'." >&2
               echo "      'mixed' accounts for a KNOWN local script, not an unexplained one." >&2
               fail=1 ;;
      esac
    done
    if [ "$any_ci" = "no" ]; then
      echo "FAIL  \`make $t\` is declared 'mixed' but NONE of its scripts runs in CI. That is 'local'." >&2
      fail=1
    fi
    [ -n "${treason[$t]:-}" ] || { echo "FAIL  \`make $t\` is declared 'mixed' with no reason naming which script is local." >&2; fail=1; }
    continue
  fi

  if [ "$want" = "local" ]; then
    if [ -z "${treason[$t]:-}" ]; then
      echo "FAIL  \`make $t\` is declared 'local' with no reason. An asymmetry without a stated reason is drift." >&2
      fail=1
    fi
    # 'local' MUST NOT BE AN ESCAPE HATCH. If every script this target runs is
    # already in CI, the honest state is 'covered' and calling it 'local' is a
    # false statement about the world -- and the exact edit someone would make
    # to silence a real gap rather than close it. Measured 2026-09-20: the first
    # version of this check let `docs|local|a reason` pass while all four of its
    # scripts ran in CI.
    #
    # A target with NO scripts (fmt, vet, race, hookcheck, evalguard, webview)
    # is not caught by this and must not be: "all of an empty set is in CI" is
    # vacuously true, which is the vacuity shape this repository keeps finding.
    t_scripts="$(make -n "$t" 2>/dev/null | grep -oE "scripts/[a-z0-9-]+\.sh" | sed 's|scripts/||' | sort -u)"
    if [ -n "$t_scripts" ]; then
      all_in_ci=yes
      for ts in $t_scripts; do
        in_set "$ts" "$ci_set" || { all_in_ci=no; break; }
      done
      if [ "$all_in_ci" = "yes" ]; then
        echo "FAIL  \`make $t\` is declared 'local', but every script it runs is in CI:" >&2
        printf '%s\n' "$t_scripts" | sed 's|^|        scripts/|' >&2
        echo "      That is 'covered'. Declaring it 'local' understates what gates a merge," >&2
        echo "      and is the edit that would hide a real asymmetry rather than close one." >&2
        fail=1
      fi
    fi
  fi
done

if [ $fail -ne 0 ]; then
  echo "" >&2
  echo "gate-parity: FAILED. \`make check\` and CI disagree about what is checked." >&2
  exit 1
fi

n_all=$(printf '%s\n' "$all_set" | grep -c .)
n_both=0; n_local=0; n_ci=0; n_manual=0
for s in $all_set; do
  case "${expect[$s]}" in
    both) n_both=$((n_both+1)) ;; local) n_local=$((n_local+1)) ;;
    ci) n_ci=$((n_ci+1)) ;; manual|lib) n_manual=$((n_manual+1)) ;;
  esac
done
echo "gate-parity: $n_all script(s) accounted for -- $n_both both, $n_local local-only, $n_ci CI-only, $n_manual manual (each asymmetry carries a reason)"

n_tall=$(printf '%s\n' "$all_targets" | grep -c .)
t_both=0; t_covered=0; t_mixed=0; t_local=0
for t in $all_targets; do
  case "${texpect[$t]}" in
    both) t_both=$((t_both+1)) ;; covered) t_covered=$((t_covered+1)) ;;
    mixed) t_mixed=$((t_mixed+1)) ;; local) t_local=$((t_local+1)) ;;
  esac
done
echo "gate-parity: $n_tall \`check\` target(s) accounted for -- $t_both run in CI by name, $t_covered covered by scripts CI runs, $t_mixed mixed, $t_local local-only with a reason"
