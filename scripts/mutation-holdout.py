#!/usr/bin/env python3
"""Choose the holdout cases for daemon/mutation_eval_test.go, mechanically.

The structural retrieval change (docs/RETRIEVAL_EVAL_TREND.md, H7) was designed
from the 12 B2 cases, so those 12 cannot show that it works on bugs nobody
studied. These cases are chosen by this script, before the change is built,
with no judgement about retrieval:

  1. Candidate files: the tracked, non-test .go files of each package below
     (that directory only), 50 lines or more, not in testdata, not a file of a
     B2 case, and not a file the change itself edits.
  2. They are shuffled with a fixed seed.
  3. In each file, in file order, the first 3 lines that hold exactly one
     comparison written with spaces around it (a < b, a != b ...), no string
     or rune literal, no channel operation, and whose text appears once in
     the file.
  4. Each is flipped (< and <=, > and >=, == and !=). A flip that does not
     build is skipped. The package's tests run with -failfast; a flip that
     makes a test fail is a case, and its -run filter is the exact name of the
     first test that failed. At most one case per file; at most PER_PACKAGE
     cases per package; it stops at TOTAL.

usage: mutation-holdout.py <checkout> > cases.json
The checkout is modified while it runs and restored after each try; use a
scratch worktree, never the one you work in.
"""
import json
import os
import random
import re
import subprocess
import sys

SEED = 20261212
TOTAL = 8
# package directory -> (module directory, package argument, at most)
PACKAGES = {
    "daemon": ("daemon", ".", 3),
    "daemon/mcp": ("daemon", "./mcp", 1),
    "clients/tui": ("clients/tui", ".", 2),
    "protocol": ("protocol", ".", 1),
    "editapply": ("editapply", ".", 1),
}
EXCLUDED = {
    # the B2 cases' files
    "daemon/toolresult.go", "daemon/images.go", "daemon/mcp/session.go", "clients/tui/sanitize.go",
    "clients/tui/latex.go", "daemon/chunkmerge.go", "daemon/autorule.go", "daemon/fallback.go",
    "protocol/peerauth.go", "protocol/argkeys.go", "daemon/scrub.go",
    # the files the change edits
    "daemon/context.go", "daemon/fileref.go", "daemon/delivery.go",
}
TEST_TIMEOUT = 1500  # seconds, per try
COMPARISON = re.compile(r" (<=|>=|==|!=|<|>) ")
FLIP = {"<=": "<", ">=": ">", "<": "<=", ">": ">=", "==": "!=", "!=": "=="}
FIRST_FAIL = re.compile(r"^--- FAIL: (\S+)", re.M)


def candidates(path):
    with open(path) as f:
        text = f.read()
    lines = text.split("\n")
    if len(lines) < 50:
        return []
    out = []
    for i, line in enumerate(lines):
        code = line.split("//", 1)[0]
        if not code.startswith("\t") or any(c in code for c in "\"`'") or "<-" in code or "chan " in code:
            continue
        ops = COMPARISON.findall(code)
        # Once in the whole file, not only as a line: the eval finds it by text.
        if len(ops) != 1 or text.count(line) != 1:
            continue
        out.append((i + 1, line, ops[0]))
        if len(out) == 3:
            break
    return out


def run(cmd, cwd, timeout):
    try:
        p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=timeout)
        return p.returncode, p.stdout + p.stderr
    except subprocess.TimeoutExpired:
        return None, ""


def main():
    root = os.path.abspath(sys.argv[1])
    files = []
    for pkg in PACKAGES:
        listed = subprocess.run(["git", "ls-files", pkg + "/*.go"], cwd=root, capture_output=True, text=True).stdout.split()
        files += [f for f in listed if os.path.dirname(f) == pkg and not f.endswith("_test.go") and f not in EXCLUDED]
    files.sort()
    random.Random(SEED).shuffle(files)

    taken, cases = {p: 0 for p in PACKAGES}, []
    for rel in files:
        pkg = os.path.dirname(rel)
        moddir, pkgarg, cap = PACKAGES[pkg]
        if taken[pkg] >= cap:
            continue
        path = os.path.join(root, rel)
        with open(path) as f:
            original = f.read()
        for lineno, line, op in candidates(path):
            mutated_line = line.replace(" %s " % op, " %s " % FLIP[op], 1)
            try:
                with open(path, "w") as f:
                    f.write(original.replace(line, mutated_line, 1))
                code, out = run(["go", "build", pkgarg], os.path.join(root, moddir), 600)
                if code != 0:
                    print("skip (does not build): %s:%d" % (rel, lineno), file=sys.stderr)
                    continue
                code, out = run(["go", "test", "-count=1", "-failfast", "-run", ".", pkgarg],
                                os.path.join(root, moddir), TEST_TIMEOUT)
            finally:
                with open(path, "w") as f:
                    f.write(original)
            first = FIRST_FAIL.search(out or "")
            if code in (None, 0) or not first:
                print("skip (no test catches it): %s:%d" % (rel, lineno), file=sys.stderr)
                continue
            name = first.group(1).split("/")[0]
            cases.append({"name": "%s-%d" % (os.path.basename(rel)[:-3], lineno), "file": rel,
                          "old": line, "new": mutated_line, "dir": moddir, "pkg": pkgarg,
                          "run": "^%s$" % re.escape(name)})
            print("case: %s:%d caught by %s" % (rel, lineno, name), file=sys.stderr)
            taken[pkg] += 1
            break
        if len(cases) >= TOTAL:
            break
    json.dump(cases, sys.stdout, indent=1)
    print()


if __name__ == "__main__":
    main()
