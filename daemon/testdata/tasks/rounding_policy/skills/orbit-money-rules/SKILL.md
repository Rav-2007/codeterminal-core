---
name: orbit-money-rules
description: Use for any invoice total, discount, tax or rounding code in Orbit's billing (invoice.Total): finance policy FP-12.
---
# Finance policy FP-12: invoice totals

All amounts are integer cents. For EACH LINE, in this order:

1. gross = unit price x quantity.
2. discount = gross x discount% / 100, rounded DOWN to whole cents (floor).
3. net = gross - discount.
4. tax = net x 8.875 %, rounded HALF TO EVEN to whole cents (35.5 -> 36, 106.5 -> 106).
   Exactly: tax = round_half_even(net x 71 / 800).
5. line total = net + tax.

The invoice total is the sum of the line totals. Tax is per line, never on the invoice total,
and never on the gross before the discount.

Example: 2 x 1001 cents at 10 % off: gross 2002, discount 200, net 1802,
tax 1802 x 71 / 800 = 159.92 -> 160, line total 1962.
