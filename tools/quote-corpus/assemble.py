import json, sys, collections
sys.path.insert(0, "build")
from common import fingerprint

def load_scores(n):
    d={}
    for line in open(f"data/scores_{n}.jsonl"):
        o=json.loads(line)
        if o["score"]>d.get(o["id"],0): d[o["id"]]=o["score"]
    return d

pools={"gr":json.load(open("raw/goodreads.json")),
       "wq":json.load(open("raw/wikiquote.json")),
       "bk":json.load(open("raw/books.json"))}
scores={k:load_scores(k) for k in pools}
src_order=["wq","bk","gr"]
seen={}
for src in src_order:
    score=scores[src]
    for it in pools[src]:
        sc=score.get(it["id"],0)
        if sc<3: continue
        fp=fingerprint(it["quote"])
        cand=dict(it); cand["llm_score"]=sc; cand["origin"]=src
        prev=seen.get(fp)
        if prev is None:
            seen[fp]=cand
        else:
            old=prev
            if (not old.get("work") and cand.get("work")) or (old.get("work") and not cand.get("work") and src=="wq"):
                cand["merged_from"]=sorted(set((old.get("merged_from") or [])+[old["origin"]]))
                seen[fp]=cand
for src in src_order:
    n=sum(1 for v in seen.values() if v["origin"]==src and v["llm_score"]>=4)
    n3=sum(1 for v in seen.values() if v["origin"]==src)
    print("dedupe",src,"score>=4",n,"score>=3",n3)

quota={"gr":10000,"wq":7000,"bk":3000}
# For each source sort all candidates by score desc; keep a pointer. Cycle sources
# proportionally so shared classic authors split their 20-quote allowance fairly.
lists={}
for src in src_order:
    items=[v for v in seen.values() if v["origin"]==src]
    items.sort(key=lambda x:(-x["llm_score"], x["id"]))
    lists[src]=items
ptrs={s:0 for s in src_order}
global_authors=collections.Counter()
picked={s:[] for s in src_order}
plan={"gr":10000,"wq":7000,"bk":3000}
seq=[]
# Build an interleaved 10:7:3 source sequence.
acc={s:0.0 for s in src_order}
for i in range(20000):
    for s in src_order: acc[s]+=plan[s]/20000
    src=max(src_order,key=lambda s:acc[s])
    acc[src]-=1
    seq.append(src)
for src in seq:
    if len(picked[src])>=quota[src]: continue
    items=lists[src]; p=ptrs[src]; found=None
    while p<len(items):
        it=items[p]; p+=1
        a=it["author"].strip().lower()
        if global_authors[a]>=22: continue
        found=it; global_authors[a]+=1; break
    ptrs[src]=p
    if found is not None:
        picked[src].append(found)
final=[]
for src in src_order:
    print("source",src,"picked",len(picked[src]),"authors",len(set(x["author"].lower() for x in picked[src])))
    final+=picked[src]
print("total",len(final),"authors",len(global_authors),"score5",sum(1 for x in final if x["llm_score"]==5),"score4",sum(1 for x in final if x["llm_score"]==4),"score3",sum(1 for x in final if x["llm_score"]==3))
json.dump(final, open("data/selected.json","w"), ensure_ascii=False)
