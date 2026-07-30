# Text A Day Local Workflow

Use the dedicated text-a-day path when you want to inspect `text-a-day` locally without Matrix.

Commands:

- `go run ./cmd/textaday help` shows the top-level help menu.
- `go run ./cmd/textaday completion bash` prints a bash completion script.
- `go run ./cmd/textaday text-a-day inspect` shows the rendered sections for today.
- `go run ./cmd/textaday text-a-day inspect 2026-07-06` inspects a specific day.
- `go run ./cmd/textaday text-a-day fetch 2026-07-06` forces a fresh fetch into the sqlite cache.
- `go run ./cmd/textaday text-a-day cache` lists cached days.
- `go run ./cmd/textaday text-a-day clear-cache` clears the sqlite cache and cached HTML files.
- `examples/config.yaml` is a minimal CLI configuration example with the word histogram already wired in and the dictionary URL frozen upstream.
- Set `text_a_day_openrouter_api_key` in the config if you want the AI Summary to come from OpenRouter instead of the local fallback summary.

The word histogram accepts either CSV with `word,count` rows or JSON containing either a `{ "word": count }` object or an array of `{ "word": "...", "count": 1 }` records. Treat it as familiarity input: higher counts mean "community already knows this word" and should suppress selection, not reward rarity. Add it later, change it later, and redeploy will pick up the new file.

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
