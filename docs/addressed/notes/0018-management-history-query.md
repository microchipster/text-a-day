# Management History Query

Goal:
- let operators inspect what the bot has shown through the management room

Backlog:
- add commands for looking up past posts by stream, date, and source ID
- add commands for showing why an item was skipped or rejected
- add commands for viewing current history depth and exhaustion state
- optionally expose a tiny API only if the Matrix command surface is too awkward

Acceptance:
- operators can answer “what did we show last week?” from Matrix
- the query path reads from the same ledger used by the selection engine
