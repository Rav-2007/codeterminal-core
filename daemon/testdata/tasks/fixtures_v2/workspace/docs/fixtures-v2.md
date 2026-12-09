# Catalog fixtures, v2

`fixtures/items.v2.json` is ONE JSON array of every item, sorted by `id`. Each item:

| field | from the legacy `fixtures/legacy/item-*.txt` | example |
|---|---|---|
| `id` | `"item-"` + the `ID` line | `"item-1007"` |
| `name` | the `NAME` line, spaces at either end removed | `"Blue Widget"` |
| `price_cents` | the `PRICE` amount in whole cents, as an integer | `1250` |
| `currency` | the `PRICE` line's three-letter currency | `"USD"` |
| `tags` | the `TAGS` line split on commas, each trimmed and lower-cased, duplicates removed, sorted | `["blue", "widget"]` |

A `PRICE` is written in any of these ways: `12.50 USD`, `12 USD` (whole), `1,250.00 USD`
(thousands separated by commas), or `USD 12.50` (currency first).
