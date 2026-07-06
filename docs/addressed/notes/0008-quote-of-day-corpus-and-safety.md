# Quote of Day Corpus and Safety

Goal:
- implement the quote feed as a randomized non-repeating corpus with safety filtering

Backlog:
- import quote sources into a structured corpus
- rotate through unused quotes before allowing any repeat
- mark rejected quotes as never-show when the LLM says they are not worth posting
- store author, source, and rejection metadata
- keep the quote room output consistent and compact

Notes:
- quotes should be selected from the unseen pool first
- safety review belongs in the selection pipeline, not as a post-processing patch

Acceptance:
- quote selection is randomized, non-repeating, and persistently tracked
- bad quotes are permanently excluded once rejected
