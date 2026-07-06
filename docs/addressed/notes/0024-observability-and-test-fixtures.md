# Observability and Test Fixtures

Goal:
- make the bot debuggable enough that delegated work can be done safely

Backlog:
- add test fixtures for each source type and each posting mode
- add selection tests for non-repeating randomized behavior
- add parser tests for scraped HTML, uploads, and deck imports
- log each selection decision with source ID, skip reason, and room target
- add smoke tests for the scheduler and room bootstrap flow

Acceptance:
- a developer can tell why an item was chosen or skipped
- the main content paths have automated coverage
