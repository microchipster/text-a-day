# Quote corpus pipeline

Offline tools used to build `fixtures/quotes.db`. Raw harvest caches are not
shipped; scoring and enrichment require `VENICE_API_KEY`.

- `common.py` cleaning, fingerprinting, rejection rules
- `harvest_wikiquote.py`, `parse_wikiquote.py`
- `parse_goodreads.py`, `harvest_books.py`, `harvest_books_more.py`
- `score.py`, `score_bk_balanced.py`
- `assemble.py`, `enrich.py`, `pairwise.py`, `refill.py`, `build_db.py`

Run from a working directory with `raw/` and `data/` matching the script paths,
then copy `data/quotes.db` to `fixtures/quotes.db` and `data/seed_quotes.json`
to `internal/feeds/seed_quotes.json`.
