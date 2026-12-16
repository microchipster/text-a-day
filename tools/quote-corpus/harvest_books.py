import os, re, sys, time, urllib.request, json
sys.path.insert(0, "build")
from common import clean_wiki, fingerprint, rejection, sentences, norm_text
BOOKS = [
 (1342,"Pride and Prejudice","Jane Austen"),(158,"Emma","Jane Austen"),(161,"Sense and Sensibility","Jane Austen"),
 (2701,"Moby-Dick","Herman Melville"),(76,"Adventures of Huckleberry Finn","Mark Twain"),(74,"The Adventures of Tom Sawyer","Mark Twain"),
 (1400,"Great Expectations","Charles Dickens"),(98,"A Tale of Two Cities","Charles Dickens"),(766,"David Copperfield","Charles Dickens"),
 (514,"Little Women","Louisa May Alcott"),(174,"The Picture of Dorian Gray","Oscar Wilde"),(1661,"The Adventures of Sherlock Holmes","Arthur Conan Doyle"),
 (145,"Middlemarch","George Eliot"),(768,"Wuthering Heights","Emily Brontë"),(84,"Frankenstein","Mary Shelley"),
 (345,"Dracula","Bram Stoker"),(541,"The Age of Innocence","Edith Wharton"),(284,"The House of Mirth","Edith Wharton"),
 (2600,"War and Peace","Leo Tolstoy"),(1399,"Anna Karenina","Leo Tolstoy"),(2554,"Crime and Punishment","Fyodor Dostoevsky"),
 (996,"Don Quixote","Miguel de Cervantes"),(1322,"Leaves of Grass","Walt Whitman"),(205,"Walden","Henry David Thoreau"),
 (408,"The Souls of Black Folk","W. E. B. Du Bois"),(160,"The Awakening","Kate Chopin"),(2413,"Madame Bovary","Gustave Flaubert"),
 (7178,"Swann's Way","Marcel Proust"),(1727,"The Odyssey","Homer"),(1497,"The Republic","Plato"),
 (2680,"Meditations","Marcus Aurelius"),(216,"Tao Te Ching","Laozi"),(1998,"Thus Spake Zarathustra","Friedrich Nietzsche"),
 (16643,"Essays","Ralph Waldo Emerson"),(58585,"The Prophet","Kahlil Gibran"),(219,"Heart of Darkness","Joseph Conrad"),
 (113,"The Secret Garden","Frances Hodgson Burnett"),(1952,"The Yellow Wallpaper","Charlotte Perkins Gilman"),
]
os.makedirs("raw/books", exist_ok=True)
for bid, title, author in BOOKS:
    fn = f"raw/books/{bid}.txt"
    if os.path.exists(fn) and os.path.getsize(fn) > 1000: continue
    for url in (f"https://www.gutenberg.org/cache/epub/{bid}/pg{bid}.txt", f"https://www.gutenberg.org/files/{bid}/{bid}-0.txt"):
        try:
            req = urllib.request.Request(url, headers={"User-Agent":"quote-corpus/0.1 (personal project; polite)"})
            data = urllib.request.urlopen(req, timeout=40).read()
            if len(data) > 5000:
                open(fn,"wb").write(data); print(bid, len(data)); break
        except Exception as e:
            pass
    time.sleep(1.0)

rows=[]; seen=set()
for bid, title, author in BOOKS:
    fn=f"raw/books/{bid}.txt"
    if not os.path.exists(fn): print("missing",bid); continue
    raw=open(fn, encoding="utf-8", errors="replace").read()
    # drop gutenberg header/footer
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
            reason=rejection(s, author)
            if reason: continue
            fp=fingerprint(s)
            if fp in seen: continue
            seen.add(fp)
            rows.append({"id":"bk-"+fp,"quote":s,"author":author,"work":title,"locator":"","category":"","source":"books"})
print("books kept", len(rows))
json.dump(rows, open("raw/books.json","w"), ensure_ascii=False)
