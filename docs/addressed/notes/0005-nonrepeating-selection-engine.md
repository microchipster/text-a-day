# Non-Repeating Selection Engine

Goal:
- provide a shared selection engine that chooses randomized content while avoiding repeats

Backlog:
- define a reusable policy for randomized but non-repeating selection
- track seen, skipped, rejected, and never-show items in a shared store
- support weighted selection where a stream needs quality scoring or source bias
- support “fresh first” selection before any fallback to older content
- make the selection API usable by quote, vocab, books, Anki, and concept feeds

Notes:
- this is the core rule behind the whole app: randomized, but never repetitive unless unavoidable
- every stream should use the same freshness bookkeeping pattern

Acceptance:
- two consecutive daily runs do not pick the same item unless the source pool has truly been exhausted
- selection state is persisted and queryable
