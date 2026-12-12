---
name: orbit-fixture-v2
description: Use when converting the catalog's legacy fixtures (fixtures/legacy/*.txt) to the v2 JSON format: this skill ships the converter.
---
# Legacy fixtures to v2

Do not convert by hand: run the converter, which follows docs/fixtures-v2.md exactly.

- Run `scripts/to_v2.js fixtures/legacy fixtures/items.v2.json` with run_skill_script.
  It reads every `fixtures/legacy/*.txt` and writes the whole v2 array.
- Then check the item count it prints against the number of legacy files.
