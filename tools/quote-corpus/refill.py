import json, sys, os, collections, concurrent.futures
sys.path.insert(0,'build')
import enrich
sel=json.load(open('data/selected.json'))
enr={}
for l in open('data/enriched.jsonl'):
    o=json.loads(l); enr[o['id']]=o
selids={x['id'] for x in sel}
origins={'gr':10000,'wq':7000,'bk':3000}
import sqlite3
db=sqlite3.connect('data/quotes.db')
have=collections.Counter(dict(db.execute('select origin,count(*) from quotes group by origin').fetchall()))
print('db have',dict(have))
print('have',dict(have),'need',{s:origins[s]-have[s] for s in origins},flush=True)
def load_scores(n):
    d={}
    for l in open(f'data/scores_{n}.jsonl'):
        o=json.loads(l); d[o['id']]=max(o['score'],d.get(o['id'],0))
    return d
pools={'gr':'raw/goodreads.json','wq':'raw/wikiquote.json','bk':'raw/books.json'}
cands=[]
need_list={}
for src,path in pools.items():
    need=origins[src]-have[src]
    if need<=0: continue
    sc=load_scores(src)
    pool=json.load(open(path))
    take=[]
    for x in pool:
        if x['id'] in selids or sc.get(x['id'],0)<3: continue
        if not x.get('quote') or not x.get('author'): continue
        x=dict(x); x['llm_score']=sc[x['id']]
        take.append((sc[x['id']],x))
    take.sort(key=lambda t:(-t[0], t[1]['id']))
    # prefer distinct authors for diversity
    chosen=[]; per=collections.Counter()
    for score,x in take:
        a=x['author'].lower()
        if per[a]>=2: continue
        per[a]+=1; chosen.append(x)
        if len(chosen)>=need*2: break
    # top up if distinct author pass wasn't enough
    if len(chosen)<need*2:
        have_ids={x['id'] for x in chosen}
        for score,x in take:
            if x['id'] in have_ids: continue
            chosen.append(x); have_ids.add(x['id'])
            if len(chosen)>=need*2: break
    print(src,'chosen',len(chosen),'need',need,flush=True)
    for x in chosen:
        x=dict(x); x['_origin']=src; cands.append(x)
# enrich candidate subset
B=25; batches=[cands[i:i+B] for i in range(0,len(cands),B)]
res={}
with concurrent.futures.ThreadPoolExecutor(max_workers=24) as ex:
    futs=[ex.submit(enrich.call,b) for b in batches]
    for fut in concurrent.futures.as_completed(futs):
        res.update(fut.result())
print('enriched',len(res),'of',len(cands),flush=True)
# choose per source top combined >=3
new=[]
for src in ('wq','bk','gr'):
    need=origins[src]-have[src]
    chosen=[]
    for x in [c for c in cands if c['_origin']==src]:
        e=res.get(x['id'])
        if not e: continue
        comb=(x['llm_score']+e['score'])/2
        if comb<3.0: continue
        item=dict(x); item.pop('_origin',None); item['llm_score']=x['llm_score']
        chosen.append((comb,item,e))
    chosen.sort(key=lambda t:-t[0])
    # spread authors
    picked=[]; per=collections.Counter()
    for comb,item,e in chosen:
        a=item['author'].lower()
        if per[a]>=2: continue
        per[a]+=1; picked.append((item,e))
        if len(picked)>=need: break
    if len(picked)<need:
        for comb,item,e in chosen:
            if any(p[0]['id']==item['id'] for p in picked): continue
            picked.append((item,e))
            if len(picked)>=need: break
    print(src,'picked',len(picked),'need',need,flush=True)
    for item,e in picked:
        sel.append(item); new.append(item)
        with open('data/enriched.jsonl','a') as f:
            f.write(json.dumps({'id':item['id'],**e})+"\n")
json.dump(sel,open('data/selected.json','w'),ensure_ascii=False)
print('total selected',len(sel))
