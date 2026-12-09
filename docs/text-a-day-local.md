# Text A Day Local Workflow

Use the dedicated text-a-day path when you want to inspect `text-a-day` locally without Matrix.

## Canonical Local Layout

With no `--config` flag, CLI uses:

```text
~/.config/text-a-day/config.yaml
~/.config/text-a-day/quotes.csv
~/.config/text-a-day/vocab_pool.csv
~/.config/text-a-day/known_words.txt
~/.config/text-a-day/word_exclusions.txt
~/.config/text-a-day/dictionary.db
~/.config/text-a-day/data/
```

`XDG_CONFIG_HOME` changes the base directory. For example, with
`XDG_CONFIG_HOME=/srv/textaday-config`, files live under

Generate config and inspect configured streams:

```bash
go run ./cmd/textaday -e
go run ./cmd/textaday streams
```

The generated config points at canonical asset paths. Put files at those paths
or provide another config with `--config /absolute/path/config.yaml`.

Required assets depend on enabled streams:

- `quotes.csv` optional; only needed for Quote of the Day.
- `vocab_pool.csv` is the Word of the Day source. It has a header row and ships
  with the repo. The stream is curated-only; there is no dictionary fallback.
- `dictionary.db` enriches pool words with pronunciation, etymology, synonyms,
  antonyms, rhymes, and translations. The Ansible role downloads it and checks
  its SHA256 automatically.
- `known_words.txt` is the general common-word hard-skip list.
- `word_exclusions.txt` is the reviewed community-known hard-skip list.
- `word_histogram.csv` is not used by the public word stream. It remains only
  for private/custom word streams.
- `data/` stores runtime state, cache, and selection history; do not put source assets there.

The CLI validates required source path configuration. It reports missing files
when trying to generate content, rather than silently selecting another source.

Commands:

- `go run ./cmd/textaday help` shows the top-level help menu.
- `go run ./cmd/textaday completion bash` prints a bash completion script.
- `go run ./cmd/textaday text-a-day inspect` shows the rendered sections for today.
- `go run ./cmd/textaday text-a-day inspect 2026-07-06` inspects a specific day.
- `go run ./cmd/textaday text-a-day fetch 2026-07-06` forces a fresh fetch into the sqlite cache.
- `go run ./cmd/textaday text-a-day cache` lists cached days.
- `go run ./cmd/textaday text-a-day clear-cache` clears the sqlite cache and cached HTML files.
- The word pool is header-aware; `word` is the item ID and `definition`/`example` win over dictionary data.
- Pool rows with `freq_band` 9 or 10 are skipped as too common.
- Set `text_a_day_ai_api_key`, `text_a_day_ai_models` (list), and `text_a_day_ai_urls` (list) in config. The URLs are required and must point to OpenAI-compatible `/v1` API endpoints. Text A Day fails before fetching source when any required AI setting is missing. Run `go run ./cmd/textaday health` to validate credentials, model access, and JSON responses. Configure quote-specific `quote_ai_*` settings when quote judging uses separate endpoints or models.

The public Word of the Day stream uses `vocab_pool.csv` only. It does not use a histogram and does not add dictionary-only words. Keep community-known words in `word_exclusions.txt`; keep general common words in `known_words.txt`. Both are hard skips.

Cache layout:

- cache root: `data/text-a-day/`
- sqlite DB: `data/text-a-day/cache.db`
- cached HTML: `data/text-a-day/YYYY/MM/DD.html`

The text-a-day fetcher reads from `https://www.itssauquet.com/pilot` and writes the parsed output into five rendered messages:

- `Details`
- `Resume`
- `Header`
- `Content`
- `AI Summary`

The CLI and bot both use the same engine, so a local inspect run should match what the bot would post.
