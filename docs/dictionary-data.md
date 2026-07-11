# Offline Dictionary Data

The word stream can enrich vocabulary entries from administrator-supplied offline
files. This follows the model used by Poet Assistant: dictionary/thesaurus data
is local and available without a network request, while pronunciation data can
provide useful rhymes.

`source.dictionary_path` accepts the WordNet SQL Project SQLite schema used by
the supplied `data/dictionary.db`, or JSON keyed by normalized word. The SQLite
loader reads the `dictionary` and `thesaurus` tables. Each JSON value may
contain `definition`, `etymology`, `synonyms`, `examples`, and `translations`.
`source.rhyme_path` accepts the same SQLite database and derives rhyme groups
from `word_variants.last_two_syllables`, or JSON keyed by normalized word with
an array of rhyme words. The bot adds these fields to candidate metadata and includes the
definition and first example in the posted body.

WordNet 3.0 is a suitable source for definitions, synonyms, and lexical
relations. CMUdict is a suitable source for pronunciation-derived rhymes. Do
not assume either dataset is covered by this repository's license: deployers
must obtain the data lawfully and preserve the applicable attribution and
license notices. Poet Assistant's upstream notices document the Princeton
WordNet and Carnegie Mellon licenses and are useful references:
<https://github.com/caarmen/poet-assistant>.

The example JSON files are deliberately tiny schema examples, not copies of
those datasets.

For the Ansible deployment, set exactly one of
`matrix_bot_text_a_day_word_dictionary_server_path` or
`matrix_bot_text_a_day_word_dictionary_url`. The role installs that exact file
as `data/dictionary.db`; the word stream uses it for both dictionary and rhyme
lookups.
