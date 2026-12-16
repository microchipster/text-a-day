import re, unicodedata, hashlib, json

MAGIC = re.compile(r"__[A-Z][A-Z0-9_]*__")

def clean_wiki(t):
    t = re.sub(r"\[\[(?:[^\]|]*\|)?([^\]]*)\]\]", r"\1", t)
    t = re.sub(r"\[https?://\S+\s+([^\]]*)\]", r"\1", t)
    t = re.sub(r"\[https?://\S+\]", "", t)
    t = t.replace("''", "").replace("'''", "").replace("''", "")
    t = re.sub(r"<[^>]+>", "", t)
    t = re.sub(r"\{\{[^{}]*\}\}", "", t)
    t = re.sub(r"\[\[?File:[^\]]*\]\]?", "", t, flags=re.I)
    t = t.replace("&nbsp;", " ")
    t = re.sub(r"\s+", " ", t).strip(" .,*")
    return t.strip()

def norm_text(t):
    t = unicodedata.normalize("NFKC", t)
    t = t.replace("“", '"').replace("”", '"').replace("‘", "'").replace("’", "'")
    t = re.sub(r"\s+", " ", t).strip().lower()
    t = re.sub(r"[^a-z0-9 ]", "", t)
    return t

def fingerprint(t):
    return hashlib.sha1(norm_text(t).encode()).hexdigest()[:16]

ABBR = re.compile(r"\b(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|vs|etc|e\.g|i\.e|cf|No|Vol|p|pp|pp?\.|Rev|Capt|Col|Gen|Lt|Sgt|Hon|Pres)\.$")

def sentences(t):
    parts, cur = [], ""
    for i, ch in enumerate(t):
        cur += ch
        if ch in ".!?":
            nxt = t[i+1:i+2]
            if nxt in ("", " ", '"', "'", "”"):
                if not ABBR.search(cur):
                    parts.append(cur.strip()); cur = ""
    if cur.strip(): parts.append(cur.strip())
    return [p for p in parts if p]

MILL_DEFAULT = {
    "debasish mridha","lailah gifty akita","sunday adelaja","roy t. bennett","mandy hale",
    "jennifer megan","aarti khurana","nishan panwar","matshona dhliwayo","chinonso wegner",
    "dr. seuss","dr seuss","theodor seuss geisel",
}

def rejection(q, author, work="", has_locator=True, mill=MILL_DEFAULT):
    if not author or len(author) < 2: return "no author"
    if author.strip().lower() in mill: return "mill author"
    if len(q) < 20: return "too short"
    if len(q) > 200: return "too long"
    if '"' in q or "“" in q or "”" in q: return "dialogue"
    if "..." in q or "…" in q: return "ellipsis"
    if re.search(r"(?i)\b(?:chapter|p\.|pp\.|page)\s*\d", q): return "citation in text"
    if len(sentences(q)) > 1: return "multi-sentence"
    if re.search(r"\[[0-9]+\]", q) or MAGIC.search(q): return "markup"
    if q.count("(") >= 2: return "parenthetical clutter"
    first = q.split()[0].lower()
    if first in ("he","she","they","it","this","that","these","those","his","her","their","its") and len(q) < 110:
        return "dangling pronoun"
    if re.match(r"(?i)^(see also|source|sources|citation|note)\b", q): return "citation"
    return None
