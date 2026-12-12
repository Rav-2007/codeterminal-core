"""Orbit's API lint: the rules every handler in the api package follows.

usage: python3 apilint.py <api folder>
Prints "apilint: OK" and exits 0, or each violation and exits 1.
"""
import os
import re
import sys

ROUTE = re.compile(r'mux\.HandleFunc\(\s*"([A-Z]+) ([^"]+)"\s*,\s*([A-Za-z_][A-Za-z0-9_]*)\s*\)')


def func_body(src, name):
    m = re.search(r"func %s\(" % re.escape(name), src)
    if not m:
        return None
    i = src.index("{", m.end())
    depth = 0
    for j in range(i, len(src)):
        if src[j] == "{":
            depth += 1
        elif src[j] == "}":
            depth -= 1
            if depth == 0:
                return src[i:j + 1]
    return None


def main():
    if len(sys.argv) != 2:
        sys.exit("usage: apilint.py <api folder>")
    src = ""
    for name in sorted(os.listdir(sys.argv[1])):
        if name.endswith(".go") and not name.endswith("_test.go"):
            with open(os.path.join(sys.argv[1], name)) as f:
                src += f.read() + "\n"
    problems, checked = [], 0
    for method, route, handler in ROUTE.findall(src):
        checked += 1
        body = func_body(src, handler)
        if body is None:
            problems.append("%s %s: its handler %s is not in the api package" % (method, route, handler))
            continue
        if method == "GET" and "{" in route and not handler.startswith("get"):
            problems.append("%s %s: a handler for one record is named get<Thing>, not %s" % (method, route, handler))
        if "{id}" in route:
            if 'ids.Parse(r.PathValue("id"))' not in body:
                problems.append("%s %s: read the id with ids.Parse(r.PathValue(\"id\"))" % (method, route))
            if "respond.NotFound(w)" not in body:
                problems.append("%s %s: an id that does not parse, or names no record, answers respond.NotFound(w)"
                                % (method, route))
            for banned in ("respond.BadRequest(", "http.Error(", "strconv."):
                if banned in body:
                    problems.append("%s %s: %s is not used for ids (SEC-7: never say which ids are valid)"
                                    % (method, route, banned.rstrip("(")))
    if problems:
        for p in problems:
            print("apilint: " + p)
        sys.exit(1)
    print("apilint: OK (%d routes checked)" % checked)


main()
