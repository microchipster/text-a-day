import csv, json, sys
sys.path.insert(0, "build")
from common import fingerprint, rejection
rows = []
rej = {}; seen=set()
with open("raw/quotes-500k.csv", newline="", encoding="utf-8", errors="replace") as f:
    r = csv.DictReader(f)
    for i, rec in enumerate(r):
        q = (rec.get("quote") or "").strip()
        a = (rec.get("author") or "").strip()
        if len(q) >= 2 and q.startswith('"') and q.endswith('"'): q = q[1:-1].strip()
        reason = rejection(q, a)
        if reason: rej[reason] = rej.get(reason, 0) + 1; continue
        fp = fingerprint(q)
        if fp in seen: rej["dupe"] = rej.get("dupe", 0) + 1; continue
        seen.add(fp)
        rows.append({"id": "gr-"+fp, "quote": q, "author": a, "work": "", "locator": "", "category": (rec.get("category") or "").strip(), "source": "goodreads"})
print("kept", len(rows), "rej", json.dumps(rej, sort_keys=True))
json.dump(rows, open("raw/goodreads.json","w"), ensure_ascii=False)
