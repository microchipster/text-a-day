# Anki Import and Card Queue

Goal:
- let an operator upload an Anki set and schedule randomized card presentation in a private room

Backlog:
- add a management-room command to create or attach an Anki study room
- import supported Anki decks or exports into a card store
- split cards into a daily queue with randomized but non-repeating selection
- persist card history so the same card is not shown again too soon
- support deck-level metadata and tags for future filtering

Acceptance:
- a deck can be uploaded and turned into a daily study queue
- already-shown cards are not immediately repeated
