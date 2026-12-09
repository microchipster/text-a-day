#!/usr/bin/env python3
"""One-time seed generator for a word-a-day vocabulary pool.

Sidecar tool: nothing here is imported by the bot at runtime. It writes a
plain CSV that another algorithm can consume as a starting point.

Usage:
    python3 build.py                 # full build, downloads corpus (~60 MB)
    python3 build.py --offline       # reuse .cache/, no network
    python3 build.py --limit 20000 --sample 25
"""

from __future__ import annotations

import argparse
import csv
import datetime as dt
import hashlib
import json
import math
import random
import sys
from collections import Counter
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent

sys.path.insert(0, str(HERE))

import corpus_source
import scoring  # noqa: E402
import wordnet_source  # noqa: E402

CSV_FIELDS = [
    "word", "pos", "definition", "example", "example_source", "synonyms",
    "antonyms", "register", "difficulty", "tier", "literary_score",
    "freq_band", "semantic_field",
]


def load_spec() -> dict:
    return json.loads((HERE / "sources.json").read_text())


def target_forms(candidates: list[scoring.Candidate], exceptions: dict[str, str]) -> dict[str, set[str]]:
    forms: dict[str, set[str]] = {}
    for cand in candidates:
        forms[cand.word] = scoring.inflections(cand.word, cand.pos, exceptions)
    return forms


def is_core_gem(row: dict) -> bool:
    """Core tier should feel like a curated list, not a frequency band."""
    return (
        1.20 <= row["_zipf"] <= 2.75
        and row["difficulty"] >= 3
        and row["_breadth"] >= 0.02
        and row["_deriv"] == 0.0
        and row["semantic_field"] in scoring.CORE_FIELDS
        and not row["word"].endswith("ness")
        and not row["word"].endswith("ly")
    )


def assign_tiers(rows: list[dict], core: int = 2000, extended: int = 8000) -> None:
    """Gated tiers: fill `core` only with strong candidates, then the rest."""
    taken = 0
    for row in rows:
        if taken >= core:
            break
        if is_core_gem(row):
            row["tier"] = "core"
            taken += 1
    if taken < core:
        # Fallback: top up core with the best remaining candidates.
        for row in rows:
            if taken >= core:
                break
            if row["tier"]:
                continue
            if row["difficulty"] >= 3 and row["_zipf"] <= 2.85 and row["_deriv"] == 0.0:
                row["tier"] = "core"
                taken += 1
    taken = 0
    for row in rows:
        if row["tier"]:
            continue
        if taken >= extended:
            break
        row["tier"] = "extended"
        taken += 1
    for row in rows:
        if not row["tier"]:
            row["tier"] = "deep"


def difficulty_for(zipf: float, word: str) -> int:
    rarity = min(1.0, max(0.0, (3.2 - zipf) / 2.2))
    length = min(1.0, max(0.0, (len(word) - 6) / 8.0))
    syllables_fit = min(1.0, (scoring.syllables(word) - 1) / 4.0)
    raw = 1.0 + 3.6 * (0.60 * rarity + 0.22 * length + 0.18 * syllables_fit)
    return max(1, min(5, int(round(raw))))


def freq_band(zipf: float) -> int:
    if zipf <= 0:
        return 1
    normalized = min(1.0, max(0.0, (zipf - 1.0) / 2.4))
    return max(1, min(10, int(round(1 + 9 * normalized))))


def register_for(definition: str) -> str:
    lowered = definition.lower()
    if "archaic" in lowered or "obsolete" in lowered:
        return "archaic"
    if "poetic" in lowered or "literary" in lowered or "rhetorical" in lowered:
        return "literary"
    if "informal" in lowered or "colloquial" in lowered or "slang" in lowered:
        return "colloquial"
    return "formal"


def single_word_synonyms(cand: scoring.Candidate, limit: int = 4) -> list[str]:
    out = []
    for word in cand.synset.lemmas:
        lowered = word.lower()
        if lowered == cand.word or "_" in word or " " in word or not lowered.isalpha():
            continue
        if len(lowered) < 3:
            continue
        out.append(lowered)
        if len(out) >= limit:
            break
    return out


def single_word_antonyms(cand: scoring.Candidate, limit: int = 3) -> list[str]:
    out = []
    for word in cand.synset.antonyms:
        lowered = word.lower()
        if lowered == cand.word or " " in lowered or not lowered.isalpha():
            continue
        out.append(lowered)
        if len(out) >= limit:
            break
    return out


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--limit", type=int, default=20000)
    parser.add_argument("--offline", action="store_true", help="no network, use cache")
    parser.add_argument("--out", type=Path, default=REPO / "fixtures" / "vocab_pool.csv")
    parser.add_argument("--meta", type=Path, default=REPO / "fixtures" / "vocab_pool.meta.json")
    parser.add_argument("--sample", type=int, default=25, help="print N random rows for QC")
    parser.add_argument("--seed", type=int, default=20260101)
    parser.add_argument("--no-zipf", action="store_true", help="skip wordfreq ranking (poorer quality)")
    args = parser.parse_args()

    spec = load_spec()
    cache = HERE / ".cache"
    cache.mkdir(parents=True, exist_ok=True)

    book_ids = [b["id"] for b in spec["gutenberg"]["books"]]
    print(f"[1/5] corpus: {len(book_ids)} pinned books", flush=True)
    lock = corpus_source.ensure_books(cache, spec["gutenberg"], offline=args.offline,
                                     lock_path=HERE / "sources.lock.json")

    corpus_key = hashlib.sha256(",".join(map(str, book_ids)).encode()).hexdigest()[:16]
    cached = corpus_source.load_cached_counts(cache, corpus_key)
    if cached:
        counts, total, per_book = cached
        print(f"      cached counts: {total:,} tokens", flush=True)
    else:
        counts, total, per_book = corpus_source.count_tokens(cache / "gutenberg", book_ids)
        corpus_source.save_cached_counts(cache, corpus_key, counts, total, per_book)
        print(f"      counted {total:,} tokens", flush=True)

    print("[2/5] wordnet: parsing", flush=True)
    wn_zip = cache / "wordnet.zip"
    if not wn_zip.exists():
        if args.offline:
            raise SystemExit("offline mode and .cache/wordnet.zip missing")
        corpus_source._fetch(spec["wordnet"]["url"], wn_zip, spec["wordnet"]["sha256"])
    by_pos = wordnet_source.load(wn_zip)
    exceptions = wordnet_source.load_exceptions(wn_zip)

    skip_words: set[str] = set()
    skip_path = REPO / "fixtures" / "known_words.txt"
    if skip_path.exists():
        skip_words = {line.strip().lower() for line in skip_path.read_text().splitlines() if line.strip()}
    print(f"      {sum(len(v) for v in by_pos.values()):,} lemmas, {len(skip_words):,} skip words", flush=True)

    print("[3/5] candidates: filtering + scoring", flush=True)
    zipf_of: dict[str, float] = {}
    if not args.no_zipf:
        try:
            from wordfreq import zipf_frequency
        except ImportError:
            print("      wordfreq not installed: falling back to corpus frequency only", flush=True)
            print("      (pip install wordfreq for the intended ranking)", flush=True)
        else:
            for lemmas in by_pos.values():
                for lemma in lemmas:
                    word = lemma.word
                    if " " not in word and word.isalpha() and word.islower():
                        zipf_of[word] = zipf_frequency(word, "en")
            print(f"      wordfreq: {len(zipf_of):,} lookups", flush=True)
    lemma_set = {l.word for p in by_pos.values() for l in p}
    verb_set = {l.word for l in by_pos["v"]}
    candidates, stats = scoring.build_candidates(
        by_pos, counts, total, zipf_of, exceptions, skip_words, lemma_set, verb_set
    )
    print(f"      {len(candidates):,} raw candidates", flush=True)

    forms = target_forms(candidates, exceptions)
    breadth_of = corpus_source.document_frequency(cache / "gutenberg", book_ids, forms)
    poetry_ids = [b["id"] for b in spec["gutenberg"]["books"] if b.get("poetry")]
    poetry_of = corpus_source.document_frequency(cache / "gutenberg", poetry_ids, forms)
    scoring.rescore(candidates, breadth_of, len(book_ids), poetry_of, len(poetry_ids))
    candidates.sort(key=lambda c: c.score, reverse=True)
    wide = sum(1 for c in candidates if c.breadth >= 0.10)
    print(f"      breadth: {wide:,} words appear in >=10% of books", flush=True)

    print("[4/5] examples: scanning corpus", flush=True)
    example_map = corpus_source.harvest_examples(cache / "gutenberg", book_ids, forms)
    book_titles = {b["id"]: f"{b['title']} — {b['author']}" for b in spec["gutenberg"]["books"]}
    print(f"      examples for {len(example_map):,} words", flush=True)

    # Deduplicate: one entry per word, and one per derivational family.
    # Within a family prefer the base form ("taciturn" over "taciturnity")
    # unless the derived form is clearly a better entry.
    by_family: dict[str, scoring.Candidate] = {}
    seen_words: set[str] = set()
    for cand in candidates:
        if cand.word in seen_words:
            continue
        seen_words.add(cand.word)
        family = scoring.family_key(scoring.spelling_key(cand.word))
        prev = by_family.get(family)
        if prev is None:
            by_family[family] = cand
            continue
        cand_is_base = cand.word == family
        prev_is_base = prev.word == family
        if cand_is_base and not prev_is_base and cand.score >= prev.score - 0.12:
            by_family[family] = cand
        elif cand.score > prev.score + 0.02:
            by_family[family] = cand
    selected = sorted(by_family.values(), key=lambda c: c.score, reverse=True)[: args.limit]

    rows: list[dict] = []
    for cand in selected:
        example, example_bid = example_map.get(cand.word, ("", 0))
        rows.append({
            "word": cand.word,
            "pos": {"n": "noun", "v": "verb", "a": "adj", "r": "adv"}[cand.pos],
            "definition": cand.synset.definition.rstrip("."),
            "example": example,
            "example_source": book_titles.get(example_bid, "") if example else "",
            "synonyms": "; ".join(single_word_synonyms(cand)),
            "antonyms": "; ".join(single_word_antonyms(cand)),
            "register": register_for(cand.synset.definition),
            "difficulty": difficulty_for(cand.zipf, cand.word),
            "tier": "",
            "literary_score": round(100 * max(0.0, min(1.0, (cand.score + 0.6) / 1.6))),
            "freq_band": freq_band(cand.zipf),
            "semantic_field": cand.synset.lexname,
            "_hits": cand.hits,
            "_score": cand.score,
            "_zipf": cand.zipf,
            "_breadth": round(cand.breadth, 3),
            "_poetry": round(cand.poetry, 3),
            "_deriv": cand.deriv,
        })
    assign_tiers(rows)
    tier_order = {"core": 0, "extended": 1, "deep": 2}
    rows.sort(key=lambda row: (tier_order[row["tier"]], -row["_score"]))

    print("[5/5] writing", flush=True)
    args.out.parent.mkdir(parents=True, exist_ok=True)
    with args.out.open("w", newline="", encoding="utf-8") as fh:
        writer = csv.DictWriter(fh, fieldnames=CSV_FIELDS, extrasaction="ignore",
                                lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)

    pos_counts = Counter(row["pos"] for row in rows)
    tier_counts = Counter(row["tier"] for row in rows)
    with_example = sum(1 for row in rows if row["example"])
    meta = {
        "generated_at": dt.datetime.now(dt.timezone.utc).isoformat(timespec="seconds"),
        "generator": "tools/vocabseed/build.py",
        "limit": args.limit,
        "entries": len(rows),
        "corpus": {
            "books": len(book_ids),
            "tokens": total,
            "per_book_tokens": {str(k): v for k, v in sorted(per_book.items())},
            "source_lock_sha256": {str(k): v for k, v in sorted(lock.items())},
        },
        "wordnet": {"version": spec["wordnet"]["version"], "sha256": spec["wordnet"]["sha256"]},
        "filters": stats,
        "pos": dict(pos_counts),
        "tiers": dict(tier_counts),
        "with_example": with_example,
        "with_example_pct": round(100 * with_example / max(1, len(rows)), 1),
        "zipf_bands": dict(sorted(Counter(row["freq_band"] for row in rows).items())),
        "zipf_used": not args.no_zipf,
        "breadth": {
            "ge_10pct_books": wide,
            "median": round(sorted(c.breadth for c in selected)[len(selected) // 2], 3) if selected else 0,
        },
        "licenses": {
            "code": "AGPL-3.0-or-later",
            "definitions": "WordNet 3.0 License (see tools/vocabseed/LICENSES.md)",
            "examples": "Public domain, Project Gutenberg",
        },
    }
    args.meta.parent.mkdir(parents=True, exist_ok=True)
    args.meta.write_text(json.dumps(meta, indent=2) + "\n")

    print(f"\nwrote {len(rows):,} rows -> {args.out}")
    print(f"tiers: {dict(tier_counts)}  pos: {dict(pos_counts)}")
    print(f"examples: {with_example:,} ({meta['with_example_pct']}%)")

    rng = random.Random(args.seed)
    if args.sample:
        print("\n--- random sample ---")
        for row in rng.sample(rows, min(args.sample, len(rows))):
            print(f"{row['tier']:8} d{row['difficulty']} {row['word']:18} {row['definition'][:70]}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
