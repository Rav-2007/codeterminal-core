---
name: orbit-error-codes
description: Use when adding or changing an error code in the billing service (codes/codes.go): the platform team's allocation rules and message format.
---
# Billing error codes

Billing owns the codes 4700-4799.

1. A new code goes AFTER THE HIGHEST CODE EVER ALLOCATED in billing, not after the highest
   one in codes.go: retired codes were deleted from the file but stay allocated forever.
2. Never reuse a retired code. The retired codes are:
   - 4712 PaymentPending (retired 2025-03)
   - 4715 CardDeclinedSoft (retired 2025-11)
   - 4716 TaxServiceDown (retired 2026-02)
   So the highest code ever allocated is 4716, and the next free one is 4717.
3. Codes added together are numbered in the order they are listed.
4. Each code has a message: "BILL-<code>: <what went wrong, lowercase>", added to Message.
