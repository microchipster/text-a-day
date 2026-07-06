# Book and Document Bite Stream

Goal:
- let an operator create a private study room from the management room, upload a book or document, and turn it into daily readable bites

Backlog:
- add a management-room command to create a private study room for a source document
- allow uploading a book, PDF, text file, or other supported document into that room flow
- extract text and metadata from the uploaded source
- run classical segmentation first, then use LLM-assisted segmentation to improve the daily bite boundaries
- store the full source, the segment map, and the current reading cursor
- choose one non-repeating bite per day from the remaining unread segments
- allow inviting other users into the private room when the operator wants a shared reading group

Notes:
- this should feel like slow steady progress through a book, not like a random snippet generator
- the selection engine still applies: each bite must be randomized within the eligible unread pool, but never repeated

Acceptance:
- a private room can be created for a book or document project
- daily posts advance through the source without repeating bites
- the room can be shared with others if invited
