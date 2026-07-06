# Management Room Command Surface

Goal:
- provide a management room where the operator can create, inspect, and control the bot

Backlog:
- add commands for creating daily rooms, private study rooms, and deck rooms
- add commands for viewing status, last run times, skipped items, and pending jobs
- add commands for managing uploads and study sessions
- add commands for querying recent history and cached selections
- keep command parsing strict and explicit so delegated work stays bounded

Notes:
- the management room should be the primary operator interface
- commands for private book/document rooms and Anki sessions should be created from here

Acceptance:
- an operator can create and manage bot rooms without editing config files
- commands are documented in a help response inside Matrix
