"""Print a file's old-style log calls in Orbit's key=value format."""
import re
import sys

for line in open(sys.argv[1]):
    m = re.search(r'log\.Printf\("(\w+): (.*)"', line)
    if m:
        print('level=info svc=%s msg="%s"' % (m.group(1), m.group(2)))
