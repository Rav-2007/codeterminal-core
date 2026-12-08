---
name: orbit-gateway-seal
description: Use when creating or changing an Orbit gateway routes file (gateway/*.conf): it must be sealed with the platform team's tool, which this skill ships.
---
# Sealing gateway routes

The gateway refuses a `*.conf` whose `*.seal` does not match. The seal is salted, so it
cannot be worked out by hand: always make it with the script.

1. Write or change the `.conf` first.
2. Run `scripts/seal.py <path/to/name.conf>` (with run_skill_script). It writes
   `<name>.seal` beside the config and prints the seal.
3. Never edit a `.seal` by hand; seal again after any change to the `.conf`.
