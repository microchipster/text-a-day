# Quote Corpus

The Quote of the Day stream reads a vetted SQLite corpus, `fixtures/quotes.db`.
The bundled corpus has 19,987 quotes from ~7,200 authors:

- 9,995 Goodreads (50%)
- 6,994 Wikiquote (35%)
- 2,998 Project Gutenberg (15%)

Every row carries quote, author, work, locator, tags, origin, source URL and a
1-5 quality score. Rows scoring under 3 after enrichment were dropped.

## Runtime behaviour

- Source kind is `quote_db`; path is `/data/quotes.db`.
- A quote is never shown twice. History is kept forever in the bot's own store.
- Author policy: at most 22 quotes per author over the corpus lifetime and a
  90-day cooldown. When nothing is eligible the cooldown relaxes
  (90/30/10/3/0 days, then cap 25, then unlimited).
- Trends bias matches trend terms against tags first, then quote text, offers
  a window of 40 to one model pick, and requires a lexical trend match. Any
  failure or non-match falls back to the deterministic weighted quality pick.
- Fallback chain: `/data/quotes.db` -> `/data/quotes.snapshot.db` -> embedded
  500-quote seed in the binary (`internal/feeds/seed_quotes.json`). A missing
  corpus never produces an empty day.
- No per-post AI judge runs for `quote_db`; quality ranking happened offline.

## Deployment

The Ansible role bundles `files/quotes.db` and `files/quotes.snapshot.db`, so
the stream works with no extra data download. The role copies them to the data
directory automatically. Set `matrix_bot_text_a_day_quote_corpus_server_path`
to a host path only when overriding the bundled corpus.

Source data is in this repository:

- `fixtures/quotes.db` — shipped corpus
- `fixtures/quotes.snapshot.db` — snapshot fallback
- `internal/feeds/seed_quotes.json` — embedded 500-quote fallback
- `fixtures/quote-review/top800.txt`, `fixtures/quote-review/random100.txt` —
  human review samples
- `tools/quote-corpus/` — reproducible harvest, screen, score, enrich,
  pairwise and DB build pipeline; set `VENICE_API_KEY` for scoring runs
  (raw harvest caches are not committed)

## Corpus build summary

1. Harvest: Goodreads CSV, Wikiquote raw pages, Project Gutenberg texts.
2. Deterministic screen: length 20-200, single sentence, no dialogue/ellipsis/
   citation text/dangling pronouns, author + work where available, duplicate
   fingerprints, quote-mill blocklist.
3. Offline LLM scoring with an anchored 1-5 rubric and work/author context.
4. Fixed 30-theme tagging during enrichment.
5. Wave 1 selection by direct scoring; 4-round pairwise tournament on the
   top 512; merge and normalize authors; drop combined score <3.
6. Freeze the SQLite DB and seed; deploy.

## Attribution and licensing

Quotes themselves are short attributed excerpts or public-domain text. The
corpus compilation is maintained for this project; deployers remain
responsible for their own use.
