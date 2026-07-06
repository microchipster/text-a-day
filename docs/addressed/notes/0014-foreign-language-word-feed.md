# Foreign Language Word Feed

Goal:
- add a word-of-the-day stream for French, Spanish, Chinese, and Thai, or any other configured language later

Backlog:
- define how each language source is configured
- import or fetch corpus data for each language
- reuse the shared non-repeating selection engine across languages
- store per-language history so one language does not repeat a word just because another language did not use it
- keep the post format consistent across languages

Acceptance:
- each language can run as its own daily room
- word selection is randomized and non-repeating per language stream
