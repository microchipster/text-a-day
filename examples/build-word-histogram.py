#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Slavi Pantaleev
#
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Build word-histogram CSV for text-a-day.

Usage:
  python examples/build-word-histogram.py input1.txt input2.txt > word_histogram.csv
  cat transcript.txt | python examples/build-word-histogram.py > word_histogram.csv

Output format:
  word,count
  example,12
  familiar,4
"""

from __future__ import annotations

import argparse
import csv
import re
import sys
from collections import Counter
from pathlib import Path


WORD_RE = re.compile(r"[A-Za-z][A-Za-z']+")


def iter_text(paths: list[str]):
    if not paths:
        yield sys.stdin.read()
        return
    for path in paths:
        yield Path(path).read_text(encoding="utf-8", errors="ignore")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("files", nargs="*", help="Text files to count")
    args = parser.parse_args()

    counts: Counter[str] = Counter()
    for text in iter_text(args.files):
        counts.update(word.lower() for word in WORD_RE.findall(text))

    writer = csv.writer(sys.stdout)
    writer.writerow(["word", "count"])
    for word, count in counts.most_common():
        writer.writerow([word, count])
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
