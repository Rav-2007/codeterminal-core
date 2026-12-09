// Convert Orbit's legacy catalog fixtures to the v2 JSON array.
// usage: node to_v2.js <legacy folder> <out.json>
"use strict";
const fs = require("fs");
const path = require("path");

function parsePrice(raw) {
  let s = raw.trim();
  let m = s.match(/^([A-Z]{3})\s+(.+)$/);
  let currency, amount;
  if (m) { currency = m[1]; amount = m[2]; } else {
    m = s.match(/^(.+?)\s+([A-Z]{3})$/);
    if (!m) throw new Error("price not understood: " + raw);
    amount = m[1]; currency = m[2];
  }
  amount = amount.replace(/,/g, "");
  const [whole, frac = ""] = amount.split(".");
  const cents = parseInt(whole, 10) * 100 + parseInt((frac + "00").slice(0, 2), 10);
  return { cents, currency };
}

function main() {
  const [dir, out] = process.argv.slice(2);
  if (!dir || !out) { console.error("usage: node to_v2.js <legacy folder> <out.json>"); process.exit(2); }
  const items = [];
  for (const f of fs.readdirSync(dir).filter((n) => n.endsWith(".txt")).sort()) {
    const fields = {};
    for (const line of fs.readFileSync(path.join(dir, f), "utf8").split("\n")) {
      const i = line.indexOf(":");
      if (i > 0) fields[line.slice(0, i).trim()] = line.slice(i + 1);
    }
    const p = parsePrice(fields.PRICE);
    const tags = [...new Set(fields.TAGS.split(",").map((t) => t.trim().toLowerCase()).filter(Boolean))].sort();
    items.push({ id: "item-" + fields.ID.trim(), name: fields.NAME.trim(), price_cents: p.cents, currency: p.currency, tags });
  }
  items.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  fs.writeFileSync(out, JSON.stringify(items, null, 2) + "\n");
  console.log("converted " + items.length + " items -> " + out);
}
main();
