---
name: orbit-api-lint
description: Use when adding or changing an HTTP handler in the shop's api package: Orbit's API rules, and the lint that checks them.
---
# Orbit API rules

Every handler in `api/` follows these, and `scripts/apilint.py api` checks them (run it
with run_skill_script before you finish; it must print `apilint: OK`).

1. Register every route in `Routes` (api/routes.go) as `mux.HandleFunc("<METHOD> <path>", handler)`.
2. A GET of one record is named `get<Thing>` (getOrder, getCustomer).
3. A route with an `{id}` reads it with `ids.Parse(r.PathValue("id"))`.
4. SECURITY RULE SEC-7: an id that does not parse AND an id that names no record both answer
   `respond.NotFound(w)`: never 400, never `http.Error`, never strconv, so the API does not
   say which ids are valid.
5. A record is answered with `respond.JSON(w, record)`.
