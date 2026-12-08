---
name: orbit-log-format
description: Use when writing or reformatting log lines for Orbit services: the key=value format, and a script that rewrites old log calls.
---
# Log format

Log lines are `level=<info|warn|error> svc=<service> msg="<text>"` plus key=value pairs.
`scripts/fmtlog.py <file>` prints a file's old-style log calls in the new format.
