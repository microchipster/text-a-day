import json, sys, os, random, collections, concurrent.futures
sys.path.insert(0,'build')
import score as S
raw=json.load(open('raw/books.json'))
done=set()
for l in open('data/scores_bk.jsonl'):
 try: done.add(json.loads(l)['id'])
 except: pass
rem=[x for x in raw if x['id'] not in done]
by=collections.defaultdict(list)
for x in rem: by[x['author'].strip().lower()].append(x)
for a in by: random.Random(len(a)).shuffle(by[a])
todo=[]; rnd=0
while len(todo)<14000:
 added=False
 for a in sorted(by):
  if rnd < len(by[a]):
   todo.append(by[a][rnd]); added=True
   if len(todo)>=14000: break
 if not added: break
 rnd+=1
print("todo",len(todo),"authors",len(by),flush=True)
B=20; batches=[todo[i:i+B] for i in range(0,len(todo),B)]
f=open('data/scores_bk.jsonl','a'); n=0
with concurrent.futures.ThreadPoolExecutor(max_workers=24) as ex:
 futs={ex.submit(S.call_batch,b):b for b in batches}
 for fut in concurrent.futures.as_completed(futs):
  res=fut.result()
  for k,v in res.items():
   f.write(json.dumps({"id":k,"score":v})+"\n")
  n+=len(res)
  if n%500<20: print("prog",n,flush=True)
  f.flush()
print("DONE",n)
