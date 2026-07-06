# Project Routing

This repo is building a Go Matrix bot that posts daily content into separate rooms.

Core product rules:
- each content stream should be its own room
- all public daily rooms should live in a common space
- every stream should choose non-repeating randomized content from its source pool
- selection should prefer fresh, unseen items before any repeat
- the bot should remember what it already showed and never silently repeat unless the backlog explicitly allows it

Implementation shape:
- use one appservice/bootstrap entrypoint
- keep the posting logic in a connector/client layer
- keep scheduling, content selection, and persistence separated into small subsystems
- prefer small, independently shippable tasks over a single umbrella implementation

Suggested stream groups:
- core bot foundation
- daily posting infrastructure
- source-specific daily feeds
- private study rooms for books and uploaded documents
- private study rooms for Anki decks
- management-room tools and historical queries
- feedback, observability, and tests

Do not expand this file into a design dump. It exists to route work into smaller notes.
