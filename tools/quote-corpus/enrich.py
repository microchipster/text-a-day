import json, os, sys, re, time, subprocess, urllib.request, concurrent.futures
KEY = os.environ["VENICE_API_KEY"]
MODEL="openai-gpt-63-astra"
THEMES=["mortality","love","craft","power","money","freedom","time","memory","solitude","friendship","work","ambition","justice","war","science","nature","mind","absurdity","courage","regret","hope","failure","art","reading","writing","travel","youth","old age","family","faith"]
SYS="You are a ruthless quotation editor. Score each quote 1-5 (5 timeless and sharp, 4 genuinely good, 3 fine, 2 bland/sentimental/needs context, 1 bad) and tag it with 0-2 themes from this exact list: "+", ".join(THEMES)+". Reject sentimentality; length is not quality. Return JSON only: {\"items\":{\"<n>\":{\"s\":<1-5>,\"t\":[\"theme\"]}}}"
def call(items, retries=4):
    lines=[]
    for i,it in enumerate(items):
        w=it.get("work") or it.get("category") or ""
        lines.append(f'{i} | {it["author"][:60]} | {w[:70]} | "{it["quote"]}"')
    body={"model":MODEL,"temperature":0.2,"max_tokens":1600,"messages":[{"role":"system","content":SYS},{"role":"user","content":"\n".join(lines)}]}
    data=json.dumps(body).encode()
    for a in range(retries):
        try:
            req=urllib.request.Request(URL,data=data,headers={"Authorization":"Bearer "+KEY,"Content-Type":"application/json"})
            out=json.load(urllib.request.urlopen(req,timeout=120))
            txt=out["choices"][0]["message"]["content"]
            m=re.search(r"\{.*\}",txt,re.S)
            if not m: raise ValueError("no json")
            obj=json.loads(m.group(0)).get("items",{})
            res={}
            for k,v in obj.items():
                try:
                    idx=int(k); sc=int(v["s"]); tags=[t for t in v.get("t",[]) if t in THEMES][:2]
                    if 0<=idx<len(items) and 1<=sc<=5:
                        res[items[idx]["id"]]={"score":sc,"tags":tags}
                except Exception: pass
            if len(res)>=max(1,len(items)//2): return res
            raise ValueError("short")
        except Exception as e:
            if a==retries-1:
                print("fail",str(e)[:100],file=sys.stderr); return {}
            time.sleep(1.5+a)
    return {}
def main():
    items=json.load(open("data/selected.json"))
    out="data/enriched.jsonl"
    done={}
    if os.path.exists(out):
        for l in open(out):
            o=json.loads(l); done[o["id"]]=o
    todo=[x for x in items if x["id"] not in done]
    print("selected",len(items),"done",len(done),"todo",len(todo),flush=True)
    B=25
    batches=[todo[i:i+B] for i in range(0,len(todo),B)]
    f=open(out,"a")
    with concurrent.futures.ThreadPoolExecutor(max_workers=24) as ex:
        futs={ex.submit(call,b):b for b in batches}
        n=0
        for fut in concurrent.futures.as_completed(futs):
            res=fut.result()
            for k,v in res.items():
                f.write(json.dumps({"id":k,**v})+"\n")
            n+=len(res)
            if n % 500 < 25: print("progress",n,flush=True)
            f.flush()
    f.close()
    print("enriched done", n, flush=True)
if __name__=="__main__": main()
