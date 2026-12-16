import csv, os, re, sys, time, urllib.request, json, collections
sys.path.insert(0, "build")
from common import fingerprint, rejection, sentences
rows = list(csv.DictReader(open("raw/pg_catalog.csv", encoding="utf-8", errors="replace")))
want = ["Essays", "Philosophy", "Poetry", "Literary Criticism", "Biography", "Short Stories", "Humor", "Satire", "Letters"]
picked = {}
for r in rows:
    if r.get("Type") != "Text" or r.get("Language") != "en": continue
    authors = r.get("Authors","")
    if not authors or "Anonymous" in authors and len(authors) < 12: continue
    if len(r.get("Title","")) < 3: continue
    shelf = r.get("Bookshelves","") + " " + r.get("Subjects","")
    if not any(w in shelf for w in want): continue
    # avoid anthologies with multiple authors
    if authors.count(";") > 1: continue
    bid = int(r["Text#"])
    if bid < 100: continue
    if authors not in picked:
        picked[authors] = (bid, r["Title"], authors.split(",")[0].strip())
    if len(picked) >= 320: break
print("authors picked", len(picked))
os.makedirs("raw/books", exist_ok=True)
meta = []
for i,(a,(bid,title,author)) in enumerate(picked.items()):
    fn = f"raw/books/{bid}.txt"
    if not os.path.exists(fn) or os.path.getsize(fn) < 1000:
        ok = False
        for url in (f"https://www.gutenberg.org/cache/epub/{bid}/pg{bid}.txt",):
            try:
                req = urllib.request.Request(url, headers={"User-Agent":"quote-corpus/0.1 (personal project; polite)"})
                data = urllib.request.urlopen(req, timeout=40).read()
                if len(data) > 5000:
                    open(fn,"wb").write(data); ok = True; break
            except Exception as e:
                pass
        time.sleep(0.7)
    if os.path.exists(fn) and os.path.getsize(fn) > 1000:
        meta.append({"id":bid,"title":title,"author":author})
json.dump(meta, open("raw/books_meta.json","w"))
print("downloaded books", len(meta))

rows_out=[]; seen=set()
for b in meta:
    raw=open(f"raw/books/{b['id']}.txt", encoding="utf-8", errors="replace").read()
    m1=re.search(r"\*\*\* START OF (?:THE|THIS) PROJECT GUTENBERG EBOOK.*?\*\*\*", raw, re.I|re.S)
    m2=re.search(r"\*\*\* END OF (?:THE|THIS) PROJECT GUTENBERG EBOOK", raw, re.I)
    if m1: raw=raw[m1.end():]
    if m2: raw=raw[:m2.start()]
    for para in re.split(r"\n\s*\n", raw):
        para=" ".join(x.strip() for x in para.strip().splitlines())
        if len(para)<30 or '"' in para or "“" in para or "”" in para: continue
        for s in sentences(para):
            s=s.strip()
            if not (30 <= len(s) <= 190): continue
            if '"' in s or "“" in s: continue
            if rejection(s, b['author']): continue
            fp=fingerprint(s)
            if fp in seen: continue
            seen.add(fp)
            rows_out.append({"id":"bk-"+fp,"quote":s,"author":b['author'],"work":b['title'],"locator":"","category":"","source":"books"})
print("books extra kept", len(rows_out))
# merge with previous books raw
old=[]
if os.path.exists("raw/books.json"):
    old=json.load(open("raw/books.json"))
seen2=set(x["id"] for x in old)
new=[x for x in rows_out if x["id"] not in seen2]
print("new unique",len(new))
json.dump(old+new, open("raw/books.json","w"), ensure_ascii=False)
