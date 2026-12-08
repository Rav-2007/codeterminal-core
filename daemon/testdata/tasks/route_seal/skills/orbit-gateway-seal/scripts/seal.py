"""Seal an Orbit gateway routes file: writes <name>.seal beside <name>.conf.

usage: python3 seal.py <path/to/name.conf>
"""
import hashlib
import sys

SALT = b"orbit-gw-v3\x00"


def normalized(text):
    lines = sorted(l.strip() for l in text.splitlines() if l.strip() and not l.strip().startswith("#"))
    return ("\n".join(lines) + "\n").encode()


def main():
    if len(sys.argv) != 2 or not sys.argv[1].endswith(".conf"):
        sys.exit("usage: seal.py <path/to/name.conf>")
    conf = sys.argv[1]
    with open(conf) as f:
        text = f.read()
    seal = hashlib.sha256(SALT + normalized(text)).hexdigest()[:16]
    out = conf[: -len(".conf")] + ".seal"
    with open(out, "w") as f:
        f.write(seal + "\n")
    print("sealed %s: %s -> %s" % (conf, seal, out))


main()
