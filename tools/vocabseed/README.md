# vocabseed

A **one-time sidecar** that generates a 20,000-entry literary vocabulary pool:
`fixtures/vocab_pool.csv`. It is not imported by the bot and has no runtime
effect. Its job is to seed a separate word-selection algorithm with a large,
ranked, licence-clean candidate list.

The committed CSV is the artifact. Re-run the generator only if you want to
change the pool, the corpus, or the ranking.

## Quickstart

`build.py` is stdlib-only except for one optional dependency:

```sh
pip install wordfreq          # optional, strongly recommended
python3 tools/vocabseed/build.py
```

Without `wordfreq` the build still runs, but frequency banding falls back to the
corpus only and ranking quality drops. Use `--no-zipf` to acknowledge that.

First run downloads about 60 MB of public-domain books plus the WordNet 3.0
archive into `tools/vocabseed/.cache/` (gitignored). Later runs are offline:

```sh
python3 tools/vocabseed/build.py --offline
```

Useful flags:

| flag | effect |
| --- | --- |
| `--limit N` | number of entries (default 20000) |
| `--offline` | never touch the network; require a warm cache |
| `--no-zipf` | skip the optional `wordfreq` pass |
| `--out PATH` / `--meta PATH` | write elsewhere |
| `--sample N` | print N random rows for a quick quality check |
| `--seed N` | sampling seed only; ranking is deterministic |

## Output

`fixtures/vocab_pool.csv`, one row per word, sorted by tier then score.

| column | meaning |
| --- | --- |
| `word` | headword, lowercase, single word |
| `pos` | `noun`, `verb`, `adj`, `adv` |
| `definition` | WordNet 3.0 gloss, trimmed, no trailing period |
| `example` | one short sentence from the pinned Gutenberg corpus, or empty |
| `example_source` | book title and author for `example` |
| `synonyms` | `; `-separated, single words only, from the same synset |
| `antonyms` | `; `-separated, where WordNet records them |
| `register` | `formal`, `literary`, `archaic`, `colloquial` |
| `difficulty` | 1 (easy) to 5 (PhD-recognition, still guessable) |
| `tier` | `core` (2000), `extended` (8000), `deep` (10000) |
| `literary_score` | 0-100 display score derived from the ranking |
| `freq_band` | 1 (rare) to 10 (common), from general-English frequency |
| `semantic_field` | WordNet lexicographer class (`noun.feeling`, `adj.all`, ...) |

`fixtures/vocab_pool.meta.json` records the build: corpus size, per-book token
counts, pinned source hashes, filter counts, tier/POS distribution, and licences.

### Tiers

* **core** - the curated-feeling 2,000: abstract, evaluative, literary, in a
  practical frequency band. Start here.
* **extended** - another 8,000 that hold up with light review.
* **deep** - the long tail. Real words, often obscure, archaic, or domain-adjacent.
  Treat this tier as a candidate pool that needs vetting, not a publishable list.

At one word per day, `core` alone is more than five years of posts.

## How the pool is built

1. **Candidate headwords** come from WordNet 3.0 (`data.*` + `index.*`), so no
   word is invented and every entry has a definition and POS.
2. **Hard filters** drop multiword lemmas, proper nouns and instance hypernyms,
   numerals, inflected forms, transparent derivations (`-ness`, `-ly`, `-ise`,
   `the act of ...`, `having ...`), obvious compounds, offensive glosses, and
   entries whose gloss reveals technical, medical, taxonomic, legal, or
   encyclopaedic subject matter.
3. **Frequency banding** uses `wordfreq` zipf scores. Words above the band are
   too common for a vocabulary expander; words below it are usually unattested
   obscurity. Zero-frequency words get a middle score rather than automatic
   rejection, so famous rarities survive.
4. **Literary attestation** comes from counting 94 pinned Project Gutenberg
   works (roughly 10.5M tokens of fiction, poetry, essays, and drama). Two
   signals are used: raw occurrences and **cross-book breadth** - how many
   distinct books use the word. Breadth matters more than raw hits, so a word
   repeated 500 times in one novel does not outrank a word used once by forty
   authors.
5. **Poetry breadth** is tracked separately over 18 verse collections, because
   "lambent", "halcyon", and "susurrus" live in poetry more than in prose.
6. **Scoring** rewards a practical rarity band, literary breadth, poetry
   presence, gloss quality, phonological substance (length/syllables), and
   semantic richness. It penalises concrete/technical domains, transparent
   morphology, and marked obscurity.
7. **Deduplication** keeps one entry per word and one per derivational family,
   preferring the base form (`taciturn` over `taciturnity`; `ardour` over
   `ardor`).
8. **Examples** are harvested from the corpus by matching inflected forms and
   picking one clean, mid-length sentence per word.

Nothing here is a black box: the scoring constants are at the top of
`scoring.py`, and the corpus is a plain list in `sources.json`.

## Reproducibility

* `sources.json` pins the WordNet archive by SHA-256 and lists every Gutenberg
  book by ID.
* `sources.lock.json` pins the SHA-256 of every downloaded book. A changed
  upstream file fails the build instead of silently altering the output.
* To re-pin after an intentional corpus change, delete `sources.lock.json`.
* `wordfreq` updates change `freq_band` and therefore ranking; record the
  version if you need byte-identical output.

## Licensing and attribution

The generated data is **not** under the repository's AGPL. See `LICENSES.md`.

* Definitions, synonyms, antonyms, and semantic fields come from WordNet 3.0,
  (c) Princeton University, under the WordNet licence. That licence must travel
  with the CSV and with any derivative.
* Examples are single sentences from public-domain Project Gutenberg texts.
  Project Gutenberg is a trademark; the generator does not redistribute the
  books themselves.
* `wordfreq` is optional and not redistributed. Only the derived 1-10 band is
  written to the CSV.

If you ship a word-a-day app built on this seed, include the WordNet notice and
a link back to this directory. That is the whole attribution requirement.

## Known limits

* **Definitions are WordNet sense-1-ish.** A heuristic picks among the first
  three senses; occasional odd senses remain (e.g. a figurative word landing on
  a concrete sense). Review before publishing.
* **Examples cover about a third of the pool.** Rare words simply do not occur
  in 94 books. The bot's existing dictionary enrichment can fill the rest.
* **No etymology.** WordNet has none; use the existing `dictionary_path`
  pipeline for that.
* **Deep tier is deliberately loose.** It is a candidate pool. Filter by
  `tier`, `difficulty`, `freq_band`, or `literary_score` before posting.
* **Frequency is general-English, not audience-specific.** Swap the band limits
  if your audience is more or less advanced.

## Extending

* Add books: append `{id, title, author, year}` (and `"poetry": true` where
  relevant) to `sources.json`, delete `sources.lock.json`, rebuild.
* Change the taste: edit `JARGON_PATTERNS`, `CORE_FIELDS`, `BANNED_FIELDS`, and
  the weights in `build_candidates` / `rescore`.
* Different size: `--limit`, and adjust the tier split in `assign_tiers`.

## Community word exclusions

The bot hard-skips words in `fixtures/word_exclusions.txt`. Rebuild the
histogram-derived candidates with:

```bash
python3 tools/vocabseed/build_exclusions.py \
  --histogram /path/to/word_histogram.csv
```

The script keeps existing entries, adds pool words at or above the count
threshold, and writes the sorted union. Review the diff before committing.

## Files

| file | role |
| --- | --- |
| `build.py` | CLI, tiering, CSV/meta writer |
| `build_exclusions.py` | refresh the reviewed community hard-skip list |
| `wordnet_source.py` | stdlib WordNet 3.0 reader (no nltk, no sqlite) |
| `corpus_source.py` | Gutenberg download, counting, example harvesting |
| `scoring.py` | filters, morphology, scoring, dedupe keys |
| `sources.json` | pinned inputs and book list |
| `sources.lock.json` | per-book SHA-256 lock |
| `LICENSES.md` | data licences and attribution text |
