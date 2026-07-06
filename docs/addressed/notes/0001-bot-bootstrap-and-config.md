# Bot Bootstrap and Config

Goal:
- create the Go appservice bot entrypoint and the minimum config/persistence wiring needed to run it repeatedly

Backlog:
- define the main executable and bridge/appservice bootstrap path
- load config from disk with clear defaults for local development
- wire the bot logger, database handle, and room client into a single startup flow
- add a startup health check that verifies the bot can connect before scheduling jobs
- keep the bootstrap surface small so content features do not leak into startup code

Notes:
- mirror the example bot pattern of a single entrypoint plus a service layer
- do not add bridge-specific semantics that this posting bot does not need

Acceptance:
- the bot starts from a single command
- config changes survive restart
- the startup path is small enough that later content features can be added without rewriting it
