import json, os, re, sys, random, time, subprocess, urllib.request, concurrent.futures
KEY = os.environ["VENICE_API_KEY"]
MODEL="openai-gpt-63-astra"
sel={x['id']:x for x in json.load(open("data/selected.json"))}
enr={}
for l in open("data/enriched.jsonl"):
    o=json.loads(l); enr[o["id"]]=o
def combined(i):
    return (sel[i]['llm_score'] + enr[i]['score'])/2
ranked=sorted(sel, key=lambda i:(-combined(i), i))[:512]
score={i:combined(i) for i in ranked}
SYS="You are a demanding quotation editor. For each pair pick the quote that would still be worth reading in fifty years as a standalone daily quote. Prefer wit, originality, and self-contained meaning; reject sentimentality, motivational slogans, and lines needing context. Return JSON only: {\"picks\":{\"<n>\": <0 or 1>}} (0 = first quote, 1 = second)."
def compare(pairs):
    lines=[]
    for n,(a,b) in enumerate(pairs):
        lines.append(f'{n} A | {sel[a]["author"][:50]} | "{sel[a]["quote"]}"\n{n} B | {sel[b]["author"][:50]} | "{sel[b]["quote"]}"')
    body={"model":MODEL,"temperature":0,"max_tokens":1200,"messages":[{"role":"system","content":SYS},{"role":"user","content":"\n\n".join(lines)}]}
    for att in range(3):
        try:
            req=urllib.request.Request(URL,data=json.dumps(body).encode(),headers={"Authorization":"Bearer "+KEY,"Content-Type":"application/json"})
            out=json.load(urllib.request.urlopen(req,timeout=90))
            txt=out["choices"][0]["message"]["content"]
            m=re.search(r"\{.*\}",txt,re.S)
            if not m: raise ValueError("nojson")
            obj=json.loads(m.group(0)).get("picks",{})
            return {int(k):int(v) for k,v in obj.items() if int(v) in (0,1)}
        except Exception as e:
            time.sleep(1.5+att)
    return {}
rnd=random.Random(77)
rounds=4
adj={i:0.0 for i in ranked}
for r in range(rounds):
    rnd.shuffle(ranked)
    pairs=[(ranked[i],ranked[i+1]) for i in range(0,len(ranked)-1,2)]
    batches=[pairs[i:i+20] for i in range(0,len(pairs),20)]
    with concurrent.futures.ThreadPoolExecutor(max_workers=12) as ex:
        futs={ex.submit(compare,b):b for b in batches}
        for fut in concurrent.futures.as_completed(futs):
            res=fut.result(); batch=futs[fut]
            for n,(a,b) in enumerate(batch):
                pick=res.get(n)
                if pick is None: continue
                win, lose=(a,b) if pick==0 else (b,a)
                adj[win]+=0.15; adj[lose]-=0.15
    print("round",r+1,"done",flush=True)
json.dump(adj,open("data/pair_adjust.json","w"))
print("adjusted",len(adj),"mean",sum(adj.values())/len(adj))
