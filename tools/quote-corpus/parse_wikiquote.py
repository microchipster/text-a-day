import os, re, json, sys
sys.path.insert(0, "build")
from common import clean_wiki, fingerprint, rejection

TOPIC_PAGES = set("""Love|Death|Wit|Courage|Money|Writing|Reading|Friendship|Time|Memory|Solitude|Hope|Regret|Failure|Art|Science|Nature|War|Justice|Power|Freedom|Work|Ambition|Youth|Old age|Family|Faith|Absurdity|Mind|Travel|Happiness|Sorrow|Anger|Fear|Wisdom|Knowledge|Truth|Lies|Language|Silence|Beauty|Music|Poetry|Politics|History|Religion|Philosophy|Mathematics|Creativity|Imagination|Childhood|Dreams|Sleep|Drinking|Food|Wine|Books|Education|Success|Wealth|Poverty|Greed|Envy|Kindness|Cruelty|Revenge|Forgiveness|Patience|Change|Progress|Technology|Computers|Internet|Media|Fame|Reputation|Humility|Pride|Honor|Duty|Loyalty|Betrayal|Marriage|Children|Mothers|Fathers|Heroes|Cowardice|Injustice|Law|Crime|Punishment|Government|Democracy|Tyranny|Revolution|Peace|Tolerance|Prejudice|Racism|Slavery|Equality|Liberty|Suicide|Immortality|God|Atheism|Prayer|Miracles|Doubt|Superstition|Reason|Logic|Paradox|Infinity|Existence|Consciousness|Identity|Hate|Jealousy|Loneliness|Anxiety|Madness|Health|Illness|Pain|Pleasure|Desire|Temptation|Virtue|Sin|Saints|Sinners|Quotations|Wikiquote""".split("|"))

def source_author_work(line, page):
    src = clean_wiki(line.lstrip("*"))
    src = re.sub(r"(?i)^(?:source|sources|quoted in|from|in|—|-|–)\s*:?\s*", "", src).strip()
    if page in TOPIC_PAGES:
        m = re.match(r"\[\[(?:[^\]|]*\|)?([^\]]+)\]\](.*)$", line.lstrip("*").strip())
        if m:
            author = clean_wiki(m.group(1))
            work = clean_wiki(m.group(2)).lstrip(", ").strip()
            return author, (work or src)[:200]
        # fallback: first clause before comma
        author = src.split(",")[0].strip()
        return author[:80], src[:200]
    return page, src[:200]

def parse_file(fn, page):
    lines = open(fn, encoding="utf-8", errors="replace").read().splitlines()
    out = []
    pending = None  # (quote, author_hint)
    for raw in lines:
        line = raw.rstrip()
        if line.startswith("**") or line.startswith("***"):
            if pending:
                q, author_hint, extra = pending
                sa, work = source_author_work(line, page)
                author = author_hint or sa
                out.append({"quote": q, "author": author, "work": work, "locator": work[:120], "page": page, "source": "wikiquote"})
                pending = None
            continue
        if not line.startswith("*"):
            if not line.strip():
                pending = None
            continue
        m = re.match(r"^\*+\s*(.*)$", line)
        body = m.group(1).strip() if m else ""
        if not body:
            continue
        # forms: "quote" -- attributed to [[Author]]; or [[Author]]: quote; or plain quote
        author_hint = ""
        am = re.search(r"\]\]\s*[:—-]", body)
        if body.startswith("[["):
            # [[Author]]: quote  OR  [[Work]]
            mm = re.match(r"^\[\[(?:[^\]|]*\|)?([^\]]+)\]\]\s*(?:[:—-]\s*)?(.*)$", body)
            if mm and len(mm.group(2)) >= 20:
                # if first link is author and rest a quote
                author_hint = clean_wiki(mm.group(1))
                body = mm.group(2)
        qtext = clean_wiki(body)
        # strip inline attribution: "Quote. — Author"
        if re.search(r"\s+[—–-]{1,2}\s+", qtext):
            pieces = re.split(r"\s+[—–-]{1,2}\s+", qtext, maxsplit=1)
            if len(pieces) == 2 and len(pieces[1]) < 60:
                qtext = pieces[0].strip()
                if not author_hint:
                    author_hint = pieces[1].strip()
                if len(author_hint) > 600 or len(author_hint) > 60: pass
        if len(qtext) < 20 or '"' in qtext[1:-1] or not qtext:
            pending = None
            continue
        # keep quoted text without outer quotes
        qtext = qtext.strip('"“”\' ')
        if len(qtext) >= 20:
            pending = (qtext, author_hint, "")
        else:
            pending = None
    return out

def author_from_page(page):
    return page
rows = []
files = sorted(os.listdir("raw/wikiquote"))
for f in files:
    page = f[:-5].replace("_", " ")
    rows += parse_file("raw/wikiquote/" + f, page)
seen = set(); kept = []; rej = {}
for r in rows:
    r["author"] = (r["author"] or "").strip()
    # prefer page as author only when page is not a theme? leave; LLM/provenance handles
    reason = rejection(r["quote"], r["author"], r.get("work",""))
    if reason: rej[reason] = rej.get(reason,0)+1; continue
    fp = fingerprint(r["quote"])
    if fp in seen: rej["dupe"] = rej.get("dupe",0)+1; continue
    seen.add(fp); r["id"] = "wq-"+fp
    kept.append(r)
print("raw", len(rows), "kept", len(kept), "rej", json.dumps(rej, sort_keys=True))
json.dump(kept, open("raw/wikiquote.json", "w"), ensure_ascii=False)
