# Vocab Sentence Generation and Validation

Goal:
- produce a strong representative sentence for the chosen word and validate that it is a good example

Backlog:
- fetch a candidate sentence from a source when possible
- fall back to an LLM-generated sentence only if the source sentence is weak
- validate the sentence with an LLM before posting it
- store the chosen sentence and the validation outcome alongside the word record
- make sure the final Matrix post includes word, meaning, and sentence in a readable shape

Notes:
- this note should not own corpus selection
- the sentence should still obey the global no-repeat policy through the shared ledger

Acceptance:
- a daily word is posted with a useful, validated sentence
- weak or bad sentences are not shown
