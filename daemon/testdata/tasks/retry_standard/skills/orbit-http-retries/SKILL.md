---
name: orbit-http-retries
description: Use when writing retry logic for Orbit's HTTP clients (retry.ShouldRetry, retry.Backoff): the HTTP retry standard ORB-HTTP-2.
---
# Orbit HTTP retry standard (ORB-HTTP-2)

- **At most 4 attempts in all**: the first and 3 retries. So no retry once attempt >= 4.
- **Retry only on 429, 502, 503 and 504.** Never on 500 (it means a bug, not load), never on
  any other status.
- **Methods**: GET, HEAD, PUT, DELETE and OPTIONS may be retried. POST and PATCH only when the
  request carries a non-empty `Idempotency-Key` header.
- **Backoff** after attempt n failed: 250 ms x 3^(n-1), capped at 5 s.
  So 250 ms, 750 ms, 2.25 s, then 5 s from the fourth on.
