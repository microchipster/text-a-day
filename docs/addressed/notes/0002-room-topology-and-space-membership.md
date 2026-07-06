# Room Topology and Space Membership

Goal:
- create and maintain one Matrix room per daily content type, then place those rooms in a shared space

Backlog:
- create the shared parent space for the bot
- create one persistent room for each public daily stream
- add each room to the shared space on first creation and on recovery
- keep room names, topics, and descriptions stable enough that users can tell streams apart
- ensure the bot can re-link rooms into the space after restart without duplicating them

Notes:
- this should be implemented as room lifecycle logic, not as a one-off admin script
- private study rooms belong in a separate note because they have different access rules

Acceptance:
- all public daily rooms appear under one shared space
- restarting the bot does not break room membership
