"""Project Gutenberg corpus: download, token counting, example harvesting.

Only public-domain texts are used. Nothing is redistributed from here:
the emitted CSV contains a *single short sentence* per word, quoted as
evidence, plus derived integer counts.
"""

from __future__ import annotations

import concurrent.futures
import gzip
import hashlib
import json
import re
import time
import urllib.request
from collections import Counter
from dataclasses import dataclass
from pathlib import Path

TOKEN = re.compile(r"[a-z]+(?:'[a-z]+)?")
START = re.compile(r"\*\*\*\s*START OF (?:THE|THIS) PROJECT GUTENBERG EBOOK.*?\*\*\*", re.I | re.S)
END = re.compile(r"\*\*\*\s*END OF (?:THE|THIS) PROJECT GUTENBERG EBOOK.*?\*\*\*", re.I | re.S)
SENT_SPLIT = re.compile(r"(?<=[.!?])\s+")
SENT_OK = re.compile(r"^[A-Z\"'(]")
HEADER_JUNK = re.compile(r"^\s*(\[Illustration|\[Figure|CHAPTER|Chapter\s+[IVXLC\d]|VOLUME|BOOK\s+[IVXLC\d])")


@dataclass(slots=True)
class CorpusStats:
    counts: Counter
    total_tokens: int
    examples: dict[str, str]
    books_used: int
    per_book: dict[int, int]


def _fetch(url: str, dest: Path, expected_sha: str | None, retries: int = 3) -> str:
    if dest.exists() and dest.stat().st_size > 50_000:
        data = dest.read_bytes()
    else:
        last: Exception | None = None
        for attempt in range(retries):
            try:
                req = urllib.request.Request(url, headers={"User-Agent": "text-a-day-vocabseed/1.0"})
                with urllib.request.urlopen(req, timeout=60) as resp:
                    data = resp.read()
                if len(data) < 50_000:
                    raise ValueError(f"short body ({len(data)} bytes)")
                dest.write_bytes(data)
                break
            except Exception as exc:  # noqa: BLE001 - retry any network error
                last = exc
                time.sleep(1.5 * (attempt + 1))
        else:
            raise RuntimeError(f"download failed: {url}: {last}")
    sha = hashlib.sha256(data).hexdigest()
    if expected_sha and sha != expected_sha:
        raise RuntimeError(f"sha256 mismatch for {dest.name}: {sha} != {expected_sha}")
    return sha


def _strip_boilerplate(text: str) -> str:
    start = START.search(text)
    end = END.search(text)
    if start:
        text = text[start.end():]
    if end:
        text = text[: end.start()]
    lines = []
    for line in text.splitlines():
        if HEADER_JUNK.match(line):
            continue
        lines.append(line)
    return "\n".join(lines)


def _sentences(text: str):
    # Project Gutenberg texts hard-wrap paragraphs at line ends. Join wrapped
    # lines back into paragraphs before splitting sentences, otherwise most
    # harvested "sentences" end mid-clause at a line break.
    block: list[str] = []
    blocks: list[str] = []
    for line in text.splitlines():
        stripped = line.strip()
        if stripped:
            if not HEADER_JUNK.match(stripped):
                block.append(stripped)
            continue
        if block:
            blocks.append(" ".join(block))
            block = []
    if block:
        blocks.append(" ".join(block))
    for paragraph in blocks:
        paragraph = re.sub(r"\s+", " ", paragraph).strip()
        if len(paragraph) < 20:
            continue
        for sentence in SENT_SPLIT.split(paragraph):
            sentence = re.sub(r"\s+", " ", sentence).strip()
            if not 8 <= len(sentence.split()) <= 28:
                continue
            if not SENT_OK.match(sentence):
                continue
            if not re.search(r'[.!?]["\'\u201d\u2019)\]]*$', sentence):
                continue
            yield sentence


def ensure_books(cache_dir: Path, spec: dict, offline: bool = False,
                 lock_path: Path | None = None) -> dict[int, str]:
    """Download all pinned books. Returns {id: sha256}.

    `lock_path` pins the exact bytes of every book so the build is
    reproducible and a silently-edited upstream file fails loudly.
    """
    book_dir = cache_dir / "gutenberg"
    book_dir.mkdir(parents=True, exist_ok=True)
    lock_path = lock_path or (cache_dir / "sources.lock.json")
    lock: dict[str, str] = json.loads(lock_path.read_text()) if lock_path.exists() else {}

    todo = []
    for book in spec["books"]:
        bid = book["id"]
        dest = book_dir / f"{bid}.txt"
        if dest.exists() and dest.stat().st_size > 50_000:
            continue
        todo.append((bid, spec["url_template"].format(id=bid), dest))

    if todo and offline:
        missing = ", ".join(str(t[0]) for t in todo)
        raise SystemExit(f"offline mode and {len(todo)} books missing: {missing}")

    def work(item):
        bid, url, dest = item
        return bid, _fetch(url, dest, lock.get(str(bid)))

    if todo:
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            for bid, sha in pool.map(work, todo):
                lock[str(bid)] = sha
                print(f"  downloaded {bid}", flush=True)
    lock_path.parent.mkdir(parents=True, exist_ok=True)
    lock_path.write_text(json.dumps(lock, indent=2, sort_keys=True) + "\n")
    return {int(k): v for k, v in lock.items()}


def count_tokens(book_dir: Path, book_ids: list[int]) -> tuple[Counter, int, dict[int, int]]:
    counts: Counter = Counter()
    total = 0
    per_book: dict[int, int] = {}
    for bid in book_ids:
        path = book_dir / f"{bid}.txt"
        raw = path.read_text(encoding="utf-8", errors="replace")
        text = _strip_boilerplate(raw).lower()
        tokens = TOKEN.findall(text)
        counts.update(tokens)
        total += len(tokens)
        per_book[bid] = len(tokens)
    return counts, total, per_book


def harvest_examples(
    book_dir: Path,
    book_ids: list[int],
    forms: dict[str, set[str]],
) -> dict[str, tuple[str, int]]:
    """Pick one clean literary sentence per lemma.

    `forms` maps lemma -> surface forms. Rebuilt into a reverse index so a
    single pass over every sentence can attribute it to one lemma.
    """
    form_to_lemma: dict[str, str] = {}
    for lemma, surfaces in forms.items():
        for surface in surfaces:
            form_to_lemma.setdefault(surface, lemma)

    best: dict[str, tuple[float, str, int]] = {}
    for bid in book_ids:
        path = book_dir / f"{bid}.txt"
        raw = path.read_text(encoding="utf-8", errors="replace")
        text = _strip_boilerplate(raw)
        for sentence in _sentences(text):
            tokens = TOKEN.findall(sentence.lower())
            if not tokens:
                continue
            hit = next((form_to_lemma[t] for t in tokens if t in form_to_lemma), None)
            if hit is None:
                continue
            seen = sum(1 for t in tokens if form_to_lemma.get(t) == hit)
            if seen == 0:
                continue
            words = tokens
            # Prefer mid-length, comma-light, single-occurrence sentences.
            score = -abs(len(words) - 16) - 3 * (seen - 1) - 2 * sentence.count(",")
            if words[0] == hit:
                score -= 4
            if '"' in sentence or ";" in sentence:
                score -= 6
            prev = best.get(hit)
            if prev is None or score > prev[0]:
                best[hit] = (score, sentence, bid)
    return {lemma: (sentence, bid) for lemma, (_, sentence, bid) in best.items()}


def load_cached_counts(cache_dir: Path, key: str) -> tuple[Counter, int, dict[int, int]] | None:
    path = cache_dir / f"counts-{key}.json.gz"
    if not path.exists():
        return None
    with gzip.open(path, "rt", encoding="utf-8") as fh:
        blob = json.load(fh)
    return Counter(blob["counts"]), blob["total"], {int(k): v for k, v in blob["per_book"].items()}


def save_cached_counts(cache_dir: Path, key: str, counts: Counter, total: int, per_book: dict[int, int]) -> None:
    path = cache_dir / f"counts-{key}.json.gz"
    with gzip.open(path, "wt", encoding="utf-8") as fh:
        json.dump({"counts": counts, "total": total, "per_book": {str(k): v for k, v in per_book.items()}}, fh)


def document_frequency(book_dir: Path, book_ids: list[int], forms: dict[str, set[str]]) -> dict[str, int]:
    """How many books use each lemma (cross-book literary breadth)."""
    form_to_lemma: dict[str, str] = {}
    for lemma, surfaces in forms.items():
        for surface in surfaces:
            form_to_lemma.setdefault(surface, lemma)
    seen: dict[str, int] = {}
    for bid in book_ids:
        path = book_dir / f"{bid}.txt"
        raw = path.read_text(encoding="utf-8", errors="replace")
        tokens = set(TOKEN.findall(_strip_boilerplate(raw).lower()))
        hits = {form_to_lemma[t] for t in tokens if t in form_to_lemma}
        for lemma in hits:
            seen[lemma] = seen.get(lemma, 0) + 1
    return seen
