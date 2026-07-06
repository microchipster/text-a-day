# Content Cache and Ledger

Goal:
- persist what was selected, posted, skipped, rejected, and hidden

Backlog:
- store selected content items with source IDs and timestamps
- store skip reasons for items rejected by heuristics or LLM review
- store never-show entries for bad quotes, bad examples, or other permanently rejected content
- store per-stream progress markers for partially consumed content like books or document feeds
- add read paths for management-room queries against the cache

Notes:
- the cache is the source of truth for non-repeating behavior
- do not bury repeat-prevention logic in source scrapers

Acceptance:
- the bot can explain why a candidate was skipped or shown
- repeat prevention survives process restarts
