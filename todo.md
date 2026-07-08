must have:

- [ ] scrape text a day + ai summary for text a day
- [ ] word of the day with sentence, ability to track words and decide if it's a good one for the day, bias from news articles, ingest a tome of "known materials" to skip words
- [ ] quote of the day, use AI to decide if it's bad and should be skipped

nice to have:

- [ ] today in history to zHistory
- [ ] news brief
- [ ] nasa images of the day
- [ ] word of the day in another language, french/spanish/chinese/thai
- [ ] math concept of the day / wikipedia pointer and llm summary
- [ ] science concept of the day / wikipedia pointer and llm summary
- [ ] daily weather report and advice
- [ ] daily market report and advice

required behavior:

- create a separate room for each type of daily notification
- put all rooms in a common space
- users share each of the different rooms, the idea is that users should all see and interact with the bot messages together
- scheduled daily posts
- caching and tracking of what was showed, always showing fresh content
- vocab word of the day needs to be informed by a large dictionary

nice to have behavior:

- ability to query the cached historical data via a management room or an API endpoint exposed if easy enough
- quote of the day should be checked with an LLM to decide "is this actually a good quote?", and if not skip it and mark it as never-show
- vocab word of the day should be able to take in a large list of known words to skip
- likewise for the wikipedia concepts
- concept of the day should come with a little puzzle to solve
- sentence to go with word of the day should also be validated with LLM to decide "is this a good representative sentence", we should ideally try to extract from literature or a real source, but can make up from llm if source didnt work well.
- abiity to learn from user emojis, read receipts, and comments
