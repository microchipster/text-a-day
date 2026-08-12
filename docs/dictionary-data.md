# Offline Dictionary Data

The word stream can enrich vocabulary entries from administrator-supplied offline
files. This follows the model used by Poet Assistant: dictionary/thesaurus data
is local and available without a network request, while pronunciation data can
provide useful rhymes.

`source.dictionary_path` accepts the WordNet SQL Project SQLite schema, a JSON
file keyed by normalized word, or a frozen HTTPS URL to either format. The
loader caches remote URLs under the user cache directory before opening them.
The SQLite loader reads the `dictionary` and `thesaurus` tables. Each JSON value
may contain `definition`, `etymology`, `synonyms`, `examples`, and
`translations`.
`source.rhyme_path` accepts the same SQLite database, a JSON file keyed by
normalized word with an array of rhyme words, or a frozen HTTPS URL to either
format. The bot adds these fields to candidate metadata and includes the
definition and first example in the posted body. For vocabulary streams,
dictionary entries not already present in `vocab.csv` supplement the CSV
candidate pool until configured candidate limit is reached. This lets the
offline dictionary provide a substantial pool while CSV rows remain useful
for curated meanings and example sentences.

WordNet 3.0 is a suitable source for definitions, synonyms, and lexical
relations. CMUdict is a suitable source for pronunciation-derived rhymes. Do
not assume either dataset is covered by this repository's license: deployers
must obtain the data lawfully and preserve the applicable attribution and
license notices. Poet Assistant's upstream notices document the Princeton
WordNet and Carnegie Mellon licenses and are useful references:
<https://github.com/caarmen/poet-assistant>.

The frozen upstream dictionary asset currently used by the examples is:

`https://github.com/caarmen/poet-assistant/raw/48b9991fcb23c3b0e324198bf42e6d16d2b8fc88/app/src/main/assets/poet_assistant.db`

The example JSON files are deliberately tiny schema examples, not copies of
those datasets.

For the Ansible deployment, the role downloads the frozen upstream dictionary
once into `data/dictionary.db` and reuses that cached file on redeploy. Delete
that file manually if you want to force a fresh download. The word stream uses
the same SQLite file for both dictionary and rhyme lookups.
