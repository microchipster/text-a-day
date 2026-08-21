# text-a-day todo

Tasks are ordered by a weighted mix of implementation ease and user impact.

## Must have

- [x] scrape text a day + ai summary for text a day
- [x] quote of the day, use AI to decide if it's bad and should be skipped
- [x] quote of the day should read from a csv corpus file
- [x] define how the quote corpus is supplied if it is too large to commit to the repo, either by server-side placement or by a fetchable source
- [x] word of the day with sentence, ability to track words and decide if it's a good one for the day, bias from news articles, ingest a tome of known materials to skip words
- [x] word of the day should use a strong college-to-graduate-level dictionary source
- [x] word of the day should generate a short, succinct enrichment bundle with best-effort sentence, etymology, optional translations, alternate usage examples, thesaurus hints, and rhyming where useful

## Product direction

- [x] let users request another word of the day or quote of the day from the bot because those are sampled from our own data, not an external live feed
- [x] keep management-room commands for shared configuration such as frequency, scheduling, and other global settings
- [x] allow config to pin a specific room id for a stream so a stream can post into an existing room instead of always creating a new one
- [x] keep room-id overrides in `vars.yml` only so non-admin users cannot point streams at arbitrary rooms
- [x] de-duplicate stream content across history and sources
- [x] if a stream runs out of fresh content or fetches fail, fall back to an older item at random and include a warning with context about the failure
- [x] let users upload or point the bot at a word histogram in csv or json so word-of-the-day can bias toward unfamiliar words
- [x] let a private DM upload histogram apply only to that user
- [x] let each user converse with the bot in a DM
- [x] let users discover and join the public space and public rooms by default
- [x] do not create private rooms by default
- [x] keep private room creation behind an explicit management-room command only
- [x] when a user is already in the corresponding public room, nudge them and require a forcing argument before creating a duplicate private space
- [x] let the user choose whether a new private room should mirror the public stream or start a custom stream of their own
- [ ] add a custom bulk-upload flow for user-provided daily-item sets so the bot can ingest them and spawn a room from them
- [ ] support image-bearing assets for those custom streams through a server path or an http asset url in `vars.yml`

## Nice to have

- [ ] math concept of the day / wikipedia pointer and llm summary
- [ ] science concept of the day / wikipedia pointer and llm summary
- [ ] today in history to zHistory
- [ ] word of the day in another language, french/spanish/chinese/thai
- [ ] nasa images of the day
- [ ] bereal room with an @room randomly to get you to be real, need web ui for this so you can post the link that takes the picture from both sides
- [ ] shared reminders, with ability to have a room that you curate membership for

## Required behavior

- [x] scheduled daily posts
- [x] caching and tracking of what was shown
- [x] prefer fresh content first
- [x] support both shared rooms and per-user private rooms
- [x] create a separate room for each type of daily notification when that makes sense
- [x] put rooms in a common space where appropriate
- [x] preserve a room-specific or user-specific history ledger so each audience can have independent repeat logic
- [x] vocab word of the day needs to be informed by a large dictionary

## Nice to have behavior

- [x] ability to query the cached historical data via a management room or an API endpoint if that is easy enough
- [x] vocab word of the day should be able to take in a large list of known words to skip
- [ ] likewise for the wikipedia concepts
- [x] sentence to go with word of the day should also be validated with LLM to decide whether it is a good representative sentence
- [ ] ideally extract sentences from literature or a real source, but fall back to LLM generation if the source does not work well
- [x] quote of the day should be checked with an LLM to decide whether it is actually a good quote, and if not skip it and mark it as never-show
- [ ] concept of the day should come with a little puzzle to solve
- [ ] ability to learn from user emojis, read receipts, and comments
- [ ] serve text a day ourselves from project gutenberg plus LLM segmentation and composition and/or serve our historical archive. train on historical

## Removed from scope

## Open questions

- [x] should the fallback-to-old-item warning be posted in the room as plain text, or as a structured note with metadata?
  - can be structured note if easy enough
- [x] should the forcing argument for duplicate private spaces be a flag, a subcommand, or a named keyword?
  - flag
- [x] should a mirrored private room keep the same stream schedule and content rules as the public room, or inherit only the stream source and allow local overrides?
  - let's just inherit, they can create a dedicated private room if they wanted to override
