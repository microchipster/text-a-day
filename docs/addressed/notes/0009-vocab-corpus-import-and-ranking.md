# Vocab Corpus Import and Ranking

Goal:
- build the word-of-day source corpus and ranking layer

Backlog:
- import the large dictionary and meaning set
- ingest a list of known words to skip
- rank candidates using quality signals and news bias if needed
- reject words already marked as known or too easy
- preserve the raw source IDs so the same word can be excluded later

Notes:
- this note is about corpus ingestion and candidate ranking only
- sentence generation and validation belong in a separate note

Acceptance:
- the bot can choose a daily word from a large corpus without repeating known items
- source and skip history are persisted
