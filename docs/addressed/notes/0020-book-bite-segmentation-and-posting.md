# Book Bite Segmentation and Posting

Goal:
- turn extracted document text into human-sized daily bites that read well in Matrix

Backlog:
- define the segmentation rules for classical boundaries like chapters, sections, and paragraphs
- use the LLM only to refine awkward boundaries or merge tiny fragments
- keep the chosen bite short enough for a daily reading room
- post the bite with enough surrounding context that the reader knows where they are in the source
- track segment IDs so already-shown bites are not repeated

Acceptance:
- the daily bite is readable on its own
- the bot can continue where it left off without repeating earlier bites
