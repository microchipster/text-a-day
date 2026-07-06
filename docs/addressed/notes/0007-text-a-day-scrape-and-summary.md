# Text a Day Scrape and Summary

Goal:
- port the legacy text-a-day scraper into the new Go bot as a daily content pipeline

Backlog:
- fetch the source document or HTML page
- extract the metadata fields and body text
- normalize the body into a readable Matrix post format
- generate or request the AI summary for the text
- post the result into the dedicated text-a-day room

Notes:
- keep the parser and the summary generation separate so each can be replaced later
- this stream should still obey non-repeating freshness rules if the upstream source rotates

Acceptance:
- a text-a-day item posts with metadata, body, and summary
- the same item is not reposted once it has been recorded
