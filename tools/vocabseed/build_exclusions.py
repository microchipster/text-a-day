#!/usr/bin/env python3
"""Rebuild the reviewed community-known word exclusion list.

Reads the current exclusions, adds pool words whose local histogram count meets
the threshold, and writes the sorted union back. Review the diff before commit.
"""

from __future__ import annotations

import argparse
import csv
from pathlib import Path


def read_pool_words(path: Path) -> set[str]:
    with path.open(newline="", encoding="utf-8") as handle:
        return {
            row["word"].strip().lower()
            for row in csv.DictReader(handle)
            if row.get("word", "").strip()
        }


def read_histogram(path: Path, threshold: int) -> set[str]:
    words: set[str] = set()
    with path.open(newline="", encoding="utf-8") as handle:
        reader = csv.DictReader(handle)
        if reader.fieldnames and "word" in reader.fieldnames and "count" in reader.fieldnames:
            for row in reader:
                try:
                    count = int(row["count"])
                except (TypeError, ValueError):
                    continue
                word = row["word"].strip().lower()
                if word and count >= threshold:
                    words.add(word)
            return words
        handle.seek(0)
        for row in csv.reader(handle):
            if len(row) < 2:
                continue
            try:
                count = int(row[1])
            except ValueError:
                continue
            word = row[0].strip().lower()
            if word and count >= threshold:
                words.add(word)
    return words


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--pool", type=Path, default=Path("fixtures/vocab_pool.csv"))
    parser.add_argument("--histogram", type=Path, required=True)
    parser.add_argument("--exclusions", type=Path, default=Path("fixtures/word_exclusions.txt"))
    parser.add_argument("--threshold", type=int, default=100)
    args = parser.parse_args()

    existing = {
        line.strip().lower()
        for line in args.exclusions.read_text(encoding="utf-8").splitlines()
        if line.strip()
    }
    pool = read_pool_words(args.pool)
    histogram = read_histogram(args.histogram, args.threshold) & pool
    merged = sorted(existing | histogram)
    args.exclusions.write_text("\n".join(merged) + "\n", encoding="utf-8")
    print(f"pool={len(pool)} histogram_hits={len(histogram)} existing={len(existing)} total={len(merged)}")


if __name__ == "__main__":
    main()
