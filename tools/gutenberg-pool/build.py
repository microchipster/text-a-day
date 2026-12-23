#!/usr/bin/env python3
"""Build an emergency passage pool from the cached Project Gutenberg books.

The pool is only used when the primary Text-a-Day source fails and cannot be
served from the historical archive. Selection remains non-repeating through the
bot's normal selection store, so the SQLite file is read-only at runtime.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import sqlite3
import statistics
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SOURCES = ROOT / "tools/vocabseed/sources.json"
CACHE = ROOT / "tools/vocabseed/.cache/gutenberg"
OUT = ROOT / "fixtures/text_pool.db"

START_RE = re.compile(r"\*\*\*\s*START OF (?:THE|THIS) PROJECT GUTENBERG EBOOK.*?\*\*\*", re.I | re.S)
END_RE = re.compile(r"\*\*\*\s*END OF (?:THE|THIS) PROJECT GUTENBERG EBOOK.*", re.I | re.S)
SENTENCE_RE = re.compile(r"[.!?](?:[\"'”’)\]]*)(?=\s|$)")
WS_RE = re.compile(r"\s+")


def clean_text(raw: str) -> str:
    raw = START_RE.sub("", raw, count=1)
    raw = END_RE.sub("", raw, count=1)
    return raw.replace("\r\n", "\n").replace("\r", "\n")


def paragraphs(text: str) -> list[str]:
    blocks: list[str] = []
    current: list[str] = []
    for line in text.split("\n"):
        stripped = line.strip()
        if stripped:
            current.append(stripped)
        elif current:
            blocks.append(WS_RE.sub(" ", " ".join(current)).strip())
            current = []
    if current:
        blocks.append(WS_RE.sub(" ", " ".join(current)).strip())
    return blocks


def sentence_count(text: str) -> int:
    return max(1, len(SENTENCE_RE.findall(text)))


def score_paragraph(text: str) -> float:
    if not 360 <= len(text) <= 1050:
        return -1.0
    sentences = sentence_count(text)
    if not 2 <= sentences <= 7:
        return -1.0
    letters = sum(c.isalpha() for c in text)
    if letters / len(text) < 0.72:
        return -1.0
    if text.count('"') + text.count('“') + text.count('”') > max(8, len(text) * 0.035):
        return -1.0
    words = re.findall(r"[A-Za-z']+", text)
    if len(words) < 60 or len(words) > 190:
        return -1.0
    if sum(1 for w in words if w.isupper() and len(w) > 1) > len(words) * 0.12:
        return -1.0
    unique_ratio = len({w.lower() for w in words}) / len(words)
    avg_word = statistics.mean(len(w) for w in words)
    length_fit = 1.0 - abs(len(text) - 650) / 650
    sentence_fit = 1.0 - abs(sentences - 4) / 5
    word_fit = 1.0 - min(1.0, abs(avg_word - 4.7) / 3.0)
    starter = text[:1]
    start_bonus = 0.08 if starter.isupper() else -0.2
    dialogue_penalty = 0.12 if ('"' in text or '“' in text) else 0.0
    return 0.5 * length_fit + 0.25 * sentence_fit + 0.2 * word_fit + 0.4 * unique_ratio + start_bonus - dialogue_penalty


def normalize(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", " ", text.lower()).strip()


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", default=str(OUT))
    parser.add_argument("--limit", type=int, default=6000)
    parser.add_argument("--per-book", type=int, default=100)
    args = parser.parse_args()

    spec = json.loads(SOURCES.read_text())
    records: list[tuple[float, dict]] = []
    seen: set[str] = set()
    for book in spec["gutenberg"]["books"]:
        path = CACHE / f"{book['id']}.txt"
        if not path.exists():
            continue
        text = clean_text(path.read_text(errors="replace"))
        paras = paragraphs(text)
        start = int(len(paras) * 0.12)
        end = int(len(paras) * 0.92)
        best: list[tuple[float, str]] = []
        for para in paras[start:end]:
            score = score_paragraph(para)
            if score <= 0:
                continue
            norm = normalize(para)
            if len(norm) < 200 or norm in seen:
                continue
            seen.add(norm)
            best.append((score, para))
        best.sort(key=lambda item: (-item[0], item[1]))
        for score, para in best[: args.per_book]:
            passage_id = "gutenberg-" + hashlib.sha256(normalize(para).encode()).hexdigest()[:16]
            records.append((score, {
                "id": passage_id,
                "title": book["title"],
                "author": book["author"],
                "year": int(book.get("year") or 0),
                "gutenberg_id": int(book["id"]),
                "text": para,
                "source_url": f"https://www.gutenberg.org/ebooks/{book['id']}",
                "score": score,
            }))

    records.sort(key=lambda item: (-item[0], item[1]["id"]))
    records = records[: args.limit]
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    if out.exists():
        out.unlink()
    db = sqlite3.connect(out)
    db.execute("""
        CREATE TABLE passages (
            id TEXT PRIMARY KEY,
            title TEXT NOT NULL,
            author TEXT NOT NULL,
            year INTEGER NOT NULL,
            gutenberg_id INTEGER NOT NULL,
            text TEXT NOT NULL,
            source_url TEXT NOT NULL,
            score REAL NOT NULL
        )
    """)
    db.executemany(
        "INSERT INTO passages (id,title,author,year,gutenberg_id,text,source_url,score) VALUES (:id,:title,:author,:year,:gutenberg_id,:text,:source_url,:score)",
        [row for _, row in records],
    )
    db.execute("CREATE INDEX idx_passages_score ON passages(score DESC)")
    db.commit()
    db.close()
    print(f"wrote {len(records)} passages from {len(spec['gutenberg']['books'])} books to {out} ({out.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
