# Scheduler and Job Runner

Goal:
- run daily posting jobs on a schedule without double-posting or drifting into stale state

Backlog:
- build a scheduler that can trigger one job per stream per day
- make the scheduler resilient to restarts and missed ticks
- store last-run state so the bot knows whether a job already ran today
- separate scheduling from source selection and posting so each can be tested independently
- add a retry policy that does not cause duplicate posts

Notes:
- the scheduler should be boring and predictable
- content selection should happen in a separate component that can be reused by all streams

Acceptance:
- each stream posts once per day unless a deliberate retry is needed
- a restart does not cause duplicate daily content
