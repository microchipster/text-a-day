# text-a-day

A self-hosted Matrix bot that posts something worth reading to each of its rooms
once a day: literary passages, quotes, a word of the day, and items from external
feeds, optionally run through AI enrichment.

## What it does

- One Matrix room per *stream* (daily passage, quote of the day, word of the day,
  news/custom feeds), grouped under a shared Matrix space.
- Per-stream scheduling (daily posting time and timezone), sources, selection
  rules (freshness, repeat delay, candidate limits), and presentation options.
- A management room for shared configuration and on-demand requests.
- Persistent state so the same content is not posted twice, with a fetch cache
  to keep external sources polite.
- Optional AI enrichment for summaries and quality gates.

## Layout

- `cmd/textaday` - the bot binary.
- `internal/` - app wiring, configuration, feeds, scheduling, selection, storage,
  Matrix posting, and presentation.
- `examples/config.yaml` - annotated sample configuration.
- `docs/` - backlog notes and the backlog methodology.
- `tools/vocabseed/` - one-time sidecar that generates the 20,000-word seed
  pool in `fixtures/vocab_pool.csv`; not part of the bot runtime.

## Build

Requires Go 1.25 or newer.

```sh
go build -tags matrix -trimpath -ldflags "-s -w" -o textaday ./cmd/textaday
```

or simply run `./build-go.sh`.

## Run

1. Create `config.yaml` from `examples/config.yaml` (or run `textaday -e` to have
   one generated) and fill in `matrix_homeserver`, `matrix_access_token`,
   `matrix_user_id`, and the streams you want.
2. Start the bot:

```sh
./textaday -c config.yaml
```

Useful flags: `-once` runs due jobs once and exits, `-uninstall` cleans up the
Matrix rooms, spaces, and runtime state, `-g` writes a generated registration
file, and `-v` enables verbose logging.

Docker users can build the image and run it with `./docker-run.sh`.

## License

AGPL-3.0-or-later. See [`LICENSE`](LICENSE).
