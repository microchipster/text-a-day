"""Minimal WordNet 3.0 reader, stdlib only.

Reads directly from the pinned NLTK wordnet.zip (see sources.json). No
nltk, no sqlite, no extraction. Parses `index.*` plus `data.*`.

WordNet licence: see LICENSES.md. Data is (c) Princeton University.
"""

from __future__ import annotations

import re
import zipfile
from dataclasses import dataclass, field
from pathlib import Path

POS_FILES = {
    "n": ("index.noun", "data.noun"),
    "v": ("index.verb", "data.verb"),
    "a": ("index.adj", "data.adj"),
    "s": ("index.adj", "data.adj"),
    "r": ("index.adv", "data.adv"),
}

# WordNet lexicographer files ("semantic fields"). Numeric prefix in data.*.
LEXNAMES = {
    0: "adj.all", 1: "adj.pert", 2: "adv.all",
    3: "noun.Tops", 4: "noun.act", 5: "noun.animal", 6: "noun.artifact",
    7: "noun.attribute", 8: "noun.body", 9: "noun.cognition",
    10: "noun.communication", 11: "noun.event", 12: "noun.feeling",
    13: "noun.food", 14: "noun.group", 15: "noun.location",
    16: "noun.motive", 17: "noun.object", 18: "noun.person",
    19: "noun.phenomenon", 20: "noun.plant", 21: "noun.possession",
    22: "noun.process", 23: "noun.quantity", 24: "noun.relation",
    25: "noun.shape", 26: "noun.state", 27: "noun.substance",
    28: "noun.time", 29: "verb.body", 30: "verb.change",
    31: "verb.cognition", 32: "verb.communication", 33: "verb.competition",
    34: "verb.consumption", 35: "verb.contact", 36: "verb.creation",
    37: "verb.emotion", 38: "verb.motion", 39: "verb.perception",
    40: "verb.possession", 41: "verb.social", 42: "verb.stative",
    43: "verb.weather", 44: "adj.ppl",
}

DATA_LINE = re.compile(r"^(\d{8}) (\d{2}) ([nvasr]) ")
INDEX_LINE = re.compile(r"^(\S+) ([nvars]) (\d+) (\d+) ")


@dataclass(slots=True)
class Synset:
    offset: str
    pos: str
    lexname: str
    lemmas: list[str]
    definition: str
    examples: list[str]
    antonyms: list[str] = field(default_factory=list)
    instance: bool = False  # proper noun / instance hypernym (@i, ~i)


@dataclass(slots=True)
class Lemma:
    word: str
    pos: str
    sense_offsets: list[str]          # most common sense first
    tagsense_cnt: int                 # semcor/brown tagged occurrences
    synsets: list[Synset] = field(default_factory=list)


def parse_gloss(raw: str) -> tuple[str, list[str]]:
    """Split a WordNet gloss into definition and example sentences."""
    parts = re.split(r';\s*"', raw)
    definition = re.sub(r"\s+", " ", parts[0]).strip().strip('"').strip()
    examples: list[str] = []
    for part in parts[1:]:
        text = re.sub(r"\s+", " ", part).strip().rstrip('"').strip()
        if text:
            examples.append(text)
    return definition, examples


def _read_data(zf: zipfile.ZipFile, name: str, pos_key: str, out: dict[tuple[str, str], Synset]) -> None:
    with zf.open(f"wordnet/{name}") as fh:
        for raw in fh:
            line = raw.decode("utf-8", "replace").rstrip("\n")
            if not DATA_LINE.match(line):
                continue
            head, _, gloss = line.partition("|")
            toks = head.split()
            offset, filenum, ss_type = toks[0], int(toks[1]), toks[2]
            w_cnt = int(toks[3], 16)  # WordNet stores word count as hex
            words = [toks[4 + 2 * i].replace("_", " ") for i in range(w_cnt)]
            pos = "a" if ss_type in ("a", "s") else ss_type
            definition, examples = parse_gloss(gloss)
            if not definition:
                continue
            out[(pos_key, offset)] = Synset(
                offset=offset,
                pos=pos,
                lexname=LEXNAMES.get(filenum, "unknown"),
                lemmas=words,
                definition=definition,
                examples=examples,
            )


def _read_pointers(zf: zipfile.ZipFile, name: str, pos_key: str, synsets: dict[tuple[str, str], Synset]) -> None:
    """Resolve antonym (!) pointers now that every synset is known."""
    with zf.open(f"wordnet/{name}") as fh:
        for raw in fh:
            line = raw.decode("utf-8", "replace").rstrip("\n")
            if not DATA_LINE.match(line):
                continue
            head = line.partition("|")[0]
            toks = head.split()
            offset, w_cnt = toks[0], int(toks[3], 16)
            start = 4 + 2 * w_cnt  # p_cnt, then 4-token pointers, then frames
            src = synsets.get((pos_key, offset))
            if src is None:
                continue
            # "!" only ever appears as an antonym pointer symbol, so scanning
            # the tail is safe even without decoding p_cnt/frames.
            for i in range(start, len(toks) - 1):
                if toks[i] in ("@i", "~i", "-i"):
                    src.instance = True
                if toks[i] != "!":
                    continue
                dst = synsets.get((pos_key, toks[i + 1]))
                if dst is None:
                    continue
                own = {w.lower() for w in src.lemmas}
                for word in dst.lemmas:
                    if word.lower() not in own and word not in src.antonyms:
                        src.antonyms.append(word)


def load(wordnet_zip: Path) -> dict[str, list[Lemma]]:
    """Return {pos: [Lemma, ...]} with senses ordered by frequency."""
    synsets: dict[tuple[str, str], Synset] = {}
    with zipfile.ZipFile(wordnet_zip) as zf:
        for pos_key, (_, data_name) in POS_FILES.items():
            data_key = "a" if pos_key == "s" else pos_key
            _read_data(zf, data_name, data_key, synsets)
        for pos_key, (_, data_name) in POS_FILES.items():
            data_key = "a" if pos_key == "s" else pos_key
            _read_pointers(zf, data_name, data_key, synsets)

    by_pos: dict[str, list[Lemma]] = {p: [] for p in ("n", "v", "a", "r")}
    with zipfile.ZipFile(wordnet_zip) as zf:
        for pos, (index_name, _) in POS_FILES.items():
            if pos == "s":  # satellites share the adjective index
                continue
            with zf.open(f"wordnet/{index_name}") as fh:
                for raw in fh:
                    line = raw.decode("utf-8", "replace").rstrip("\n")
                    if not INDEX_LINE.match(line):
                        continue
                    toks = line.split()
                    word, wpos, synset_cnt, p_cnt = toks[0], toks[1], int(toks[2]), int(toks[3])
                    sense_cnt, tagsense_cnt = int(toks[4 + p_cnt]), int(toks[5 + p_cnt])
                    offsets = toks[6 + p_cnt: 6 + p_cnt + synset_cnt]
                    lemma = Lemma(
                        word=word.replace("_", " "),
                        pos="a" if wpos == "s" else wpos,
                        sense_offsets=offsets,
                        tagsense_cnt=tagsense_cnt,
                    )
                    lemma.synsets = [synsets[(pos, o)] for o in offsets if (pos, o) in synsets]
                    if lemma.synsets:
                        by_pos[lemma.pos].append(lemma)
    return by_pos


def load_exceptions(wordnet_zip: Path) -> dict[str, str]:
    """WordNet inflection exception tables, e.g. 'went' -> 'go'."""
    mapping: dict[str, str] = {}
    with zipfile.ZipFile(wordnet_zip) as zf:
        for name in ("noun.exc", "verb.exc", "adj.exc", "adv.exc"):
            with zf.open(f"wordnet/{name}") as fh:
                for raw in fh:
                    toks = raw.decode("utf-8", "replace").split()
                    if len(toks) >= 2:
                        mapping.setdefault(toks[0], toks[1])
    return mapping
