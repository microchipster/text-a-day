import json, os, sys, re, time, random, subprocess, urllib.request, concurrent.futures, threading
sys.path.insert(0, "build")
from common import rejection

KEY = os.environ["VENICE_API_KEY"]
MODEL = "openai-gpt-63-astra"

RUBRIC = """Score 1-5 for how good this is as a standalone daily quotation, judged for decades of repetition.
5 = timeless, dry or sharp, works alone, earns its keep. Examples: "Who, being loved, is poor?" (Wilde); "If there's no money in poetry, neither is there poetry in money" (Graves); "I got my heart's desire, and there my troubles began." (Grossman).
4 = genuinely good, memorable, minor wear.
3 = fine, forgettable but not embarrassing.
2 = bland, sentimental, motivational-poster, or needs context.
1 = bad: vague, clichéd, mangled grammar, or meaningless alone.
Reject sentimentality and self-help warmth. Length is not quality. Do not reward fame. A quote that only makes sense with surrounding action or an unnamed "he/she" scores 1-2.
Return JSON only: {"scores": {"<n>": <1-5>, ...}} with one entry per numbered item."""

SYS = "You are a ruthless quotation editor."

def call_batch(items, retries=5):
    lines = []
    for i, it in enumerate(items):
        w = it.get("work") or it.get("category") or ""
        lines.append(f'{i} | {it["author"][:60]} | {w[:80]} | "{it["quote"]}"')
    body = {"model": MODEL, "temperature": 0.2, "max_tokens": 900,
            "messages": [{"role":"system","content":SYS},{"role":"user","content":RUBRIC+"\n\n"+"\n".join(lines)}]}
    data = json.dumps(body).encode()
    for attempt in range(retries):
        try:
            req = urllib.request.Request(URL, data=data, headers={"Authorization":"Bearer "+KEY,"Content-Type":"application/json"})
            out = json.load(urllib.request.urlopen(req, timeout=120))
            txt = out["choices"][0]["message"]["content"]
            m = re.search(r"\{.*\}", txt, re.S)
            if not m: raise ValueError("no json")
            obj = json.loads(m.group(0))
            scores = obj.get("scores", obj)
            res = {}
            for k, v in scores.items():
                try:
                    idx = int(k)
                    sc = int(v["score"]) if isinstance(v, dict) else int(v)
                    if 0 <= idx < len(items) and 1 <= sc <= 5:
                        res[items[idx]["id"]] = sc
                except Exception:
                    pass
            if len(res) >= max(1, len(items)//2):
                return res
            raise ValueError(f"short result {len(res)}/{len(items)}")
        except Exception as e:
            if attempt == retries-1:
                print("FAIL batch:", str(e)[:120], file=sys.stderr)
                return {}
            time.sleep(1.5 + attempt)
    return {}

def run(source_path, out_path, target_pass, seed, max_scan=None, prefer_work=False):
    pool = json.load(open(source_path))
    rnd = random.Random(seed)
    rnd.shuffle(pool)
    if prefer_work:
        pool.sort(key=lambda x: 0 if (x.get("work") or x.get("category")) else 1)
    done = {}
    if os.path.exists(out_path):
        for line in open(out_path):
            try:
                o = json.loads(line); done[o["id"]] = o["score"]
            except: pass
    passed = sum(1 for v in done.values() if v >= 4)
    remaining = [x for x in pool if x["id"] not in done]
    if max_scan: remaining = remaining[:max_scan]
    print(source_path, "pool", len(pool), "already", len(done), "passed", passed, "remaining", len(remaining), flush=True)
    lock = threading.Lock()
    f = open(out_path, "a")
    B = 20
    batches = [remaining[i:i+B] for i in range(0, len(remaining), B)]
    idx = 0
    passed_local = passed
    stop = False
    def worker(batch):
        return call_batch(batch)
    with concurrent.futures.ThreadPoolExecutor(max_workers=24) as ex:
        futs = {}
        while (idx < len(batches) or futs) and (passed_local < target_pass and not stop):
            while idx < len(batches) and len(futs) < 48 and (passed_local + 100 < target_pass):
                fut = ex.submit(worker, batches[idx]); futs[fut] = batches[idx]; idx += 1
            if not futs:
                break
            done_futs, _ = concurrent.futures.wait(futs, return_when=concurrent.futures.FIRST_COMPLETED)
            for fut in done_futs:
                batch = futs.pop(fut)
                res = fut.result()
                with lock:
                    for it in batch:
                        if it["id"] in res:
                            sc = res[it["id"]]
                            f.write(json.dumps({"id": it["id"], "score": sc}, ensure_ascii=False)+"\n")
                            passed_local += 1 if sc >= 4 else 0
                    f.flush()
            if idx % 300 < 48:
                print("progress", idx, "batches; passed", passed_local, "/", target_pass, flush=True)
            if passed_local >= target_pass:
                stop = True; break
    f.close()
    print("DONE", source_path, "scored", len(done), "passed", passed_local, flush=True)

if __name__ == "__main__":
    which = sys.argv[1]
    if which == "test":
        pool=json.load(open("raw/wikiquote.json"))[:30]
        t=time.time(); r=call_batch(pool); print(len(r), r, "sec", round(time.time()-t,1))
    elif which == "wq": run("raw/wikiquote.json","data/scores_wq.jsonl", 7000, 101, prefer_work=True)
    elif which == "wq_all": run("raw/wikiquote.json","data/scores_wq.jsonl", 99999, 105, prefer_work=True)
    elif which == "gr": run("raw/goodreads.json","data/scores_gr.jsonl", 10000, 102, max_scan=32000)
    elif which == "bk": run("raw/books.json","data/scores_bk.jsonl", 3000, 103, max_scan=100000)
