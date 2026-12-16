import json, sqlite3, os, sys, re
sys.path.insert(0,"build")
from common import fingerprint

selected=json.load(open("data/selected.json"))

PLACEHOLDERS={'unknown','anonymous','anon','unattributed','nonauthor','none','null','na','notavailable','notspecified'}
def norm_author(a):
    a=re.sub(r"\s+"," ",a).strip(" .,;:'\"")
    a=re.sub(r"(?i)^(?:attributed to|quoted by|as quoted in|source)\s*:?\s*","",a)
    a=re.split(r"\s+in\s+|\s*\(|,\s*", a)[0].strip(" .,;:'\"")
    # restore missing periods on separated initials: "G K Chesterton" -> "G. K. Chesterton"
    toks=a.split()
    for i,t in enumerate(toks[:-1]):
        if len(t)==1 and t.isalpha() and t.isupper(): toks[i]=t+"."
    return " ".join(toks)
def valid_quote(q,a):
    if not a or len(a)<2: return False
    n=lambda x: re.sub(r"[^a-z0-9]","",x.lower())
    if n(a) in PLACEHOLDERS: return False
    if n(q)==n(a): return False
    if len(a)>=4 and (n(a) in n(q) or n(q) in n(a)): return False
    return True

enriched={}
if os.path.exists("data/enriched.jsonl"):
    for l in open("data/enriched.jsonl"):
        o=json.loads(l); enriched[o["id"]]=o
pair_adj={}
if os.path.exists("data/pair_adjust.json"):
    pair_adj=json.load(open("data/pair_adjust.json"))
# fallback tags via deterministic keywords if enrichment missing
KEYWORDS={
 "mortality":["death","die","dead","grave","mortality","funeral","dust"],
 "love":["love","lover","beloved","heart","kiss","desire"],
 "craft":["write","writing","word","poem","poetry","art","paint","music"],
 "power":["power","rule","king","throne","state","dominion"],
 "money":["money","wealth","gold","coin","debt","rich","poor"],
 "freedom":["free","freedom","liberty","prison","chain"],
 "time":["time","hour","day","year","clock","moment"],
 "memory":["memory","remember","forget","past","remembrance"],
 "solitude":["alone","solitude","lonely","solitary"],
 "friendship":["friend","friendship","companion"],
 "work":["work","labour","labor","toil","duty","business"],
 "ambition":["ambition","fame","glory","greatness","honor"],
 "justice":["justice","law","court","judge","right","wrong"],
 "war":["war","battle","army","soldier","enemy","peace"],
 "science":["science","nature","reason","experiment","knowledge"],
 "nature":["nature","tree","river","mountain","sea","sky","flower"],
 "mind":["mind","thought","think","reason","soul","understanding"],
 "absurdity":["absurd","nonsense","folly","fool","ridiculous"],
 "courage":["courage","brave","fear","dare"],
 "regret":["regret","repent","remorse","sorrow"],
 "hope":["hope","faith","trust","believe"],
 "failure":["fail","failure","mistake","error","ruin"],
 "art":["art","artist","beauty","picture","painting"],
 "reading":["read","reading","book","library","author"],
 "writing":["write","writing","pen","paper","word","book"],
 "travel":["travel","journey","road","ship","sea","country"],
 "youth":["youth","young","child","boy","girl"],
 "old age":["old","age","aged","elder","wrinkle","gray"],
 "family":["family","father","mother","son","daughter","child","home"],
 "faith":["god","faith","religion","prayer","church","heaven","soul"],
 "war":["war","battle","sword","gun","fight"],
}
def infer_tags(q):
    ql=q.lower(); out=[]
    for tag,kws in KEYWORDS.items():
        if any(w in ql for w in kws): out.append(tag)
    return out[:2]

if os.path.exists("data/quotes.db"): os.remove("data/quotes.db")
db=sqlite3.connect("data/quotes.db")
db.executescript("""
CREATE TABLE quotes(
 id TEXT PRIMARY KEY, quote TEXT NOT NULL, author TEXT NOT NULL,
 work TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0,
 locator TEXT NOT NULL DEFAULT '', tags TEXT NOT NULL DEFAULT '',
 source_url TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '',
 score REAL NOT NULL DEFAULT 3, weight REAL NOT NULL DEFAULT 1,
 status TEXT NOT NULL DEFAULT 'approved'
);
CREATE TABLE author(name TEXT PRIMARY KEY, shown_count INTEGER NOT NULL DEFAULT 0, last_shown_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE history(quote_id TEXT PRIMARY KEY, shown_at INTEGER, author TEXT, status TEXT);
CREATE INDEX idx_quotes_status ON quotes(status);
CREATE INDEX idx_quotes_author ON quotes(author);
""")
rows=[]
for it in selected:
    norm_a=norm_author(it["author"])
    if not valid_quote(it["quote"], norm_a):
        continue
    it=dict(it); it["author"]=norm_a
    e=enriched.get(it["id"],{})
    new_sc=float(e.get("score", it.get("llm_score",3)))
    old_sc=float(it.get("llm_score",3))
    sc=round((old_sc+new_sc)/2 + pair_adj.get(it["id"],0.0), 3)
    if sc < 3.0:
        continue
    tags=e.get("tags")
    if tags is None or tags==[]:
        tags=infer_tags(it["quote"])
    tags=",".join(tags[:2])
    work=it.get("work") or ""
    if it.get("origin")=="wq" and it.get("page"):
        url="https://en.wikiquote.org/wiki/"+it["page"].replace(" ","_")
    elif it.get("origin")=="bk":
        url=it.get("source_url") or ""
    else:
        url=it.get("source_url") or ""
    weight=(max(sc,3)-2)**2
    rows.append((it["id"], it["quote"].strip(), it["author"].strip(), work.strip(), int(it.get("year") or 0),
                 it.get("locator","").strip(), tags, url, it.get("origin",""), sc, weight))
db.executemany("INSERT OR REPLACE INTO quotes(id,quote,author,work,year,locator,tags,source_url,origin,score,weight) VALUES(?,?,?,?,?,?,?,?,?,?,?)", rows)
authors=set(r[2].strip().lower() for r in rows)
db.executemany("INSERT OR IGNORE INTO author(name) VALUES(?)", [(a,) for a in authors])
db.commit()
n=db.execute("select count(*) from quotes").fetchone()[0]
print("quotes",n,"authors",len(authors))
from collections import Counter
print("origins",db.execute("select origin,count(*) from quotes group by origin").fetchall())
print("tags",Counter(t for r in rows for t in (r[6].split(",") if r[6] else [])).most_common(8))
# top 500 seed for embedded fallback, preferring breadth of authors
seed=[]
used=Counter()
for r in sorted(rows,key=lambda r:(-r[9],r[0])):
    a=r[2].lower()
    if used[a]>=2: continue
    used[a]+=1; seed.append({"id":r[0],"quote":r[1],"author":r[2],"work":r[3],"year":r[4],"locator":r[5],"tags":r[6],"source_url":r[7],"origin":r[8],"score":r[9]})
    if len(seed)>=500: break
json.dump(seed, open("data/seed_quotes.json","w"), ensure_ascii=False, indent=1)
print("seed",len(seed))
