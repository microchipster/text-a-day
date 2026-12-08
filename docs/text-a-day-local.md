# Text A Day Local Workflow

Use the dedicated text-a-day path when you want to inspect `text-a-day` locally without Matrix.

## Canonical Local Layout

With no `--config` flag, CLI uses:

```text
~/.config/text-a-day/config.yaml
~/.config/text-a-day/quotes.csv
~/.config/text-a-day/vocab.csv
~/.config/text-a-day/known_words.txt
~/.config/text-a-day/word_histogram.csv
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

- `quotes.csv` required for enabled Quote of the Day stream.
- `vocab.csv` seeds enabled Word of the Day stream with curated meanings and
  example sentences.
- `dictionary.db` supplies word definitions, synonyms, etymology, rhymes, and
  Google Ngram frequencies. Dictionary-only words can supplement CSV candidates
  when `disable_dictionary_fallback` is false.
- `known_words.txt` supplies excluded/known words and may be empty. Keep it
  populated with common words so the fallback cannot surface them.
- `word_histogram.csv` is optional community familiarity data. It is only used
  when a word has no Google Ngram frequency.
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
- `examples/config.yaml` is a minimal CLI configuration example with the word histogram already wired in and the dictionary URL frozen upstream.
- Set `text_a_day_ai_api_key`, `text_a_day_ai_models` (list), and `text_a_day_ai_urls` (list) in config. The URLs are required and must point to OpenAI-compatible `/v1` API endpoints. Text A Day fails before fetching source when any required AI setting is missing. Run `go run ./cmd/textaday health` to validate credentials, model access, and JSON responses. Configure quote-specific `quote_ai_*` settings when quote judging uses separate endpoints or models.

The word histogram accepts either CSV with `word,count` rows or JSON containing either a `{ "word": count }` object or an array of `{ "word": "...", "count": 1 }` records. Treat it as familiarity input: higher counts mean "community already knows this word" and should suppress selection, not reward rarity. Add it later, change it later, and redeploy will pick up the new file.

Word source options:

- `disable_dictionary_fallback: true` keeps the stream to curated `vocab.csv` rows.
- `min_word_frequency` and `max_word_frequency` filter dictionary fallback and curated words with a known Google Ngram frequency. Zero-frequency curated words are allowed; zero-frequency dictionary words are not when a band is configured.
- Prefer curated rows for quality. Use the frequency band as a guard, not as a way to turn the whole dictionary into a word list.

Use `examples/build-word-histogram.py` to generate a personal histogram from local text.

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
