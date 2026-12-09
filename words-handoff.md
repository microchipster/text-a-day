> Status: implemented in simplified form. The public word stream is pool-only,
> has no dictionary fallback, drops legacy positional CSV support, skips
> `freq_band` 9-10, and uses `word_exclusions.txt` as the reviewed community
> hard-skip list. The legacy/backwards-compatibility tasks below are obsolete.

# Words handoff — vocabulary pool integration

**Status:** seed data is ready. This document is the implementation brief for the
Go agent. No bot code has been changed yet.

**Goal:** make the Word of the Day stream feel like a curated literary
vocabulary club, not a random dictionary feed, using the 20,000-word pool in
`fixtures/vocab_pool.csv`.

---

## 0. Decisions

1. **Use the committed CSV as-is.** `fixtures/vocab_pool.csv` is the seed; do not
   regenerate it during integration. `fixtures/vocab_pool.meta.json` is provenance
   only and is not read at runtime.
2. **Keep `kind: vocab_csv`.** Make the corpus parser header-aware instead of
   adding a new source kind. Legacy `vocab.csv` (`id,word,definition,example`)
   must keep working unchanged.
3. **CSV wins for definition/example.** The dictionary database is only an
   enrichment source for IPA, etymology, rhymes, translations, and for filling
   missing definitions/examples.
4. **Deterministic ladder, not random picks.** Word streams should advance
   through a curriculum sorted by tier → difficulty → score. The existing
   `PickForward` in `internal/selection/selection.go` is written for this but is
   currently unused; wire it for word streams.
5. **No AI call when the CSV already has an example sentence.** That keeps posts
   deterministic, free, and literary. AI remains a fallback for the ~66% of
   words without a harvested example, and for IPA when missing.
6. **Community layer is phased.** Phase 1 is correct, high-quality daily posts.
   Phase 2 adds tier rotation, reactions, and a weekly recap. Phase 3 adds a
   quiz. Do not block Phase 1 on Phase 2.

---

## 1. The artifact

Path: `fixtures/vocab_pool.csv` (UTF-8, LF, 20,000 rows + header, ~2.8 MB).

```
word,pos,definition,example,example_source,synonyms,antonyms,register,
difficulty,tier,literary_score,freq_band,semantic_field
```

| column | notes |
| --- | --- |
| `word` | lowercase, single word, unique |
| `pos` | `noun`, `verb`, `adj`, `adv` |
| `definition` | one WordNet gloss, no trailing period, 3-20 words typical |
| `example` | real Gutenberg sentence, may be empty (33.7% filled) |
| `example_source` | `Title — Author`, empty when no example |
| `synonyms` / `antonyms` | `; ` separated, single words, may be empty |
| `register` | `formal`, `literary`, `archaic`, `colloquial` |
| `difficulty` | 1-5 |
| `tier` | `core` (2000), `extended` (8000), `deep` (10000) |
| `literary_score` | 0-100 |
| `freq_band` | 1 (rare) - 10 (common) |
| `semantic_field` | WordNet class, e.g. `noun.feeling` |

Current distribution: noun 9623, adj 6601, verb 3648, adv 128.
All rows are single-word, base-form, non-proper, and already exclude
`fixtures/known_words.txt`.

Tier meaning for scheduling:

* `core` — publishable now. Best daily material. 5+ years at one per day.
* `extended` — publishable with light review. Use after core or mixed in.
* `deep` — real but often obscure/archaic. Use only as an explicit "deep cut"
  and expect periodic duds.

### Serving order

Do **not** post CSV order directly. Sort in Go before selection:

```go
tierRank := map[string]int{"core": 0, "extended": 1, "deep": 2}
sort.SliceStable(candidates, func(i, j int) bool {
    a, b := candidates[i], candidates[j]
    if tierRank[a.Metadata["tier"]] != tierRank[b.Metadata["tier"]] {
        return tierRank[a.Metadata["tier"]] < tierRank[b.Metadata["tier"]]
    }
    if a.Metadata["difficulty"] != b.Metadata["difficulty"] {
        return a.Metadata["difficulty"] < b.Metadata["difficulty"]
    }
    return a.Metadata["literary_score"] > b.Metadata["literary_score"]
})
```

That gives an onboarding ramp: easy, useful words first; difficulty rises inside
each tier. `hard difficulty` + `deep` only after months, which is correct.

---

## 2. Go implementation tasks

### Task 1 — Header-aware vocab parsing (required)

File: `internal/feeds/corpus.go`

Today `recordToCandidate` assumes fixed positions:

```go
itemID := record[0]   // id
word   := record[1]   // word
meaning:= record[2]   // definition
sentence:=record[3]   // example
```

With the new file, that yields `Title == "noun"`. Fix by detecting a header row
and mapping by name.

Add:

```go
type vocabColumns struct {
    id, word, pos, definition, example, exampleSource int
    synonyms, antonyms, register, difficulty, tier    int
    literaryScore, freqBand, semanticField            int
}

func detectVocabColumns(record []string) (vocabColumns, bool) {
    cols := vocabColumns{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
    index := map[string]int{}
    for i, cell := range record {
        key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(cell)), " ", "_")
        if key != "" {
            index[key] = i
        }
    }
    word, hasWord := index["word"]
    def, hasDef := index["definition"]
    if !hasWord || !hasDef {
        return cols, false
    }
    cols.word, cols.definition = word, def
    cols.id = index["id"] // -1 when absent
    cols.pos = index["pos"]
    cols.example = index["example"]
    cols.exampleSource = index["example_source"]
    cols.synonyms = index["synonyms"]
    cols.antonyms = index["antonyms"]
    cols.register = index["register"]
    cols.difficulty = index["difficulty"]
    cols.tier = index["tier"]
    cols.literaryScore = index["literary_score"]
    cols.freqBand = index["freq_band"]
    cols.semanticField = index["semantic_field"]
    return cols, true
}
```

In `Candidates()`:

* Read all records.
* If `len(records) > 0`, call `detectVocabColumns(records[0])`.
* If header detected: use it for every row after index 0.
* Else: legacy positional behaviour (current code path), including `id`.
* `ItemID`: use `id` when present; otherwise use the normalized word. `word` is
  unique in the pool, so it is a stable ID.
* `Title`: word. `Body`: definition + `\n\n` + example.
* Populate metadata:

```go
metadata := map[string]string{
    "word":             word,
    "definition":       definition,
    "part_of_speech":   pos,
    "sentence":         example,
    "example_source":   exampleSource,
    "synonyms":         synonyms,
    "antonyms":         antonyms,
    "register":         register,
    "difficulty":       difficulty,
    "tier":             tier,
    "literary_score":   literaryScore,
    "freq_band":        freqBand,
    "semantic_field":   semanticField,
}
```

Do **not** set `"meaning"` for pool rows. `formatWordBody` renders both
`definition` and `meaning` when they differ, which would duplicate the text.

Acceptance:

* Loading `fixtures/vocab_pool.csv` yields `Title == word`, not `pos`.
* Loading legacy `fixtures/vocab.csv` produces byte-identical candidates to
  before (existing tests must stay green).
* A malformed header falls back to positional parsing rather than erroring.
* Unit test with a 3-row fixture asserting all metadata keys.

### Task 2 — Source metadata precedence (required)

File: `internal/feeds/corpus.go`, `applyWordEnrichment`

Current code overwrites `metadata["definition"]` with the dictionary definition
and appends it to `Body`. For the pool this would replace curated WordNet senses
and duplicate text.

Add to `model.SourceSpec`:

```go
PreferSourceMetadata bool `json:"prefer_source_metadata,omitempty"`
```

When true:

* Only set `metadata["definition"]` from the dictionary if it is empty.
* Do not append the dictionary definition to `Body` if a source definition
  exists.
* Dictionary examples may go to `metadata["examples"]` only if the source has no
  `sentence`; otherwise skip them.
* Only fill `synonyms`, `antonyms`, `part_of_speech`, and `register` when the
  source value is empty.
* Always allow pronunciation, etymology, rhymes, and translations to fill
  missing values.

When false, preserve current behaviour exactly.

Acceptance: rendering a pool row produces exactly one `Definition` section and
one `Example sentence` section.

### Task 3 — Frequency filters (required)

The config default is:

```json
"min_word_frequency": 500,
"max_word_frequency": 50000
```

Those values are for the `poet_assistant.db` frequency scale. Most pool words are
absent from that dictionary, so their `Frequency` is 0 and
`wordFrequencyAllowed` rejects them when a minimum is set.

For the pool stream set both to `0`:

```json
"min_word_frequency": 0,
"max_word_frequency": 0
```

Also consider zeroing `candidate.Frequency` for pool rows so
`vocabularyWeight` does not apply its own frequency preference on top of the
already-ranked CSV. Not required in deterministic mode, but required if you keep
`Pick` (random weighted) for any word stream.

Acceptance: with a 20,000-row pool and min/max 0, all rows survive
`shouldSkipCorpusCandidate`; spot-check `perspicacious`, `susurrus`,
`defenestrate`.

### Task 4 — Deterministic curriculum (required)

File: `internal/app/app.go`

`NextStream` and `Next` currently use `s.selector.Pick(...)` for all streams.
`PickForward` exists in `internal/selection/selection.go` and its doc says word
streams use it. Wire it:

* Before selection, if `s.isWordSource(spec)`, sort candidates as in §1.
* Call `PickForward(..., lastItemID := state.LastItemID)`.
* Keep `Pick` for non-word streams and for `Next` when no `lastItemID` exists.
* If `PickForward` returns "all candidates filtered" (end of ladder), wrap to the
  first item instead of failing: pick the lowest-order unseen candidate, and log
  that the ladder wrapped. With 20k rows this is years away; still handle it.

Acceptance:

* Two consecutive scheduled runs in a fresh state pick row 1 then row 2.
* Manual `next` skips the just-posted word and advances forward.
* `history word-of-the-day` shows monotonically increasing `tier`/`difficulty`
  over the first 30 days (core, difficulty 2-3).

### Task 5 — Rendering for community (required)

File: `internal/app/word_boost.go`, `formatWordBody`

Keep the existing glyph style. Add, in order, capped at four sections:

1. `Pronunciation` — IPA from dictionary/AI if available.
2. `Definition` — source definition, plus POS in the label/line:
   `📖 adjective · having a ready insight into things; shrewd`
   Use `part_of_speech` metadata.
3. `Example sentence` — source sentence, then attribution on a second line:
   `— Middlemarch, George Eliot` (only when `example_source` is non-empty).
4. `Thesaurus` — existing `formatThesaurus`, or `Synonyms: a; b`.
   Skip when empty.

Footer line, outside sections:

* Weekday/core: `core · day 42`
* Deep cut: `deep cut · day 42` (only show the tier when it is `deep`).
* Do not show `difficulty/5` publicly; keep it for scheduling.

Acceptance: golden test for a `core` row with example, and for a `deep` row
without example. Post stays under Matrix event size; no duplicated definition.

### Task 6 — Decouple IPA from example sentences (required for polish)

File: `internal/app/word_boost.go`, `boostWordCandidate`

Current behaviour returns early when `metadata["sentence"]` exists:

```go
if sentence := strings.TrimSpace(candidate.Metadata["sentence"]); sentence != "" {
    return candidate, false, nil
}
```

Consequence: pool rows with examples never get IPA/rhymes from the AI, even when
the dictionary has no pronunciation.

Change to:

* If `sentence` exists, skip only the sentence-generation part.
* If `pronunciation` is empty (or `rhymes` is empty and the stream uses them),
  still issue the metadata request. Either split the prompt into
  `sentence` vs `metadata` modes or add a `metadata_only` flag to the request.
* For rows without `sentence`, keep the existing combined request.

If no AI key is configured, leave optional fields empty; do not fail the post.

Acceptance: pool row with example and no dictionary IPA gets IPA when AI is
configured; without AI, post still succeeds.

### Task 7 — Config and deployment (required)

Stream config is JSON (`config.json`, key `streams`). Replace the existing word
stream source with:

```json
{
  "id": "word-of-the-day",
  "name": "Word of the Day",
  "kind": "public",
  "room": {
    "name": "Word of the Day",
    "topic": "Daily literary word · WordNet 3.0 · examples from Project Gutenberg",
    "kind": "public"
  },
  "schedule": { "daily_at": "09:30", "timezone": "UTC" },
  "source": {
    "kind": "vocab_csv",
    "path": "vocab_pool.csv",
    "dictionary_path": "dictionary.db",
    "rhyme_path": "dictionary.db",
    "prefer_source_metadata": true,
    "disable_dictionary_fallback": true,
    "weight_bias": 0,
    "min_word_frequency": 0,
    "max_word_frequency": 0
  },
  "selection": { "fresh_first": true, "repeat_delay_days": 3650, "max_candidates": 25000 }
}
```

Notes:

* Paths are resolved relative to the config directory as today; copy
  `fixtures/vocab_pool.csv` there during deploy.
* Keep `known_words.txt` as `known_words_path`/`excluded_path` if the deployment
  already has it. The pool was built against that list, so overlap is minimal.
* `max_candidates` is currently only defaulted, not enforced; set it high anyway
  so a future implementation does not truncate to 128.
* Do not ship `fixtures/vocab_pool.meta.json` to the bot host; it is provenance.

### Task 8 — Migration from the old 193-word list (required)

Old rows use `ItemID = w1..w193`; new rows use the word as `ItemID`.
A word already posted from the old list can be posted again because the
fingerprint (title+body) changes.

Before switching:

1. Extract old words:
   `tail -n +2 fixtures/vocab.csv | cut -d, -f2 >> fixtures/word_exclusions.txt`
2. Deploy `word_exclusions.txt` next to `known_words.txt`.
3. Set `excluded_path` to that file (or append to `known_words.txt`).
4. Leave existing selection state intact; old `w*` records remain valid history.

Acceptance: none of the 193 old words appear in the first 100 pool picks.

### Task 9 — Attribution in-product (required)

Add a pinned message in the word room (or extend the room topic):

```
Words from WordNet 3.0 (Princeton University WordNet, wordnet.princeton.edu).
Example sentences from public-domain Project Gutenberg texts.
Seed data and generator: tools/vocabseed (see LICENSES.md).
```

`tools/vocabseed/LICENSES.md` is the authoritative notice. Do not claim the CSV
is AGPL; it is a WordNet/Gutenberg compilation.

---

## 3. Community experience spec

### Weekly rhythm

| day | content |
| --- | --- |
| Mon-Fri | one `core` word, difficulty 2-4, from the ladder |
| Saturday | one `extended` "weekend word" |
| Sunday | weekly recap: 7 words, one fill-in-the-blank quiz, top community sentence |

Implement Sunday recap as a separate scheduled job or a second stream. If the
scheduler only supports daily runs, gate it by `time.Weekday() == time.Sunday`
inside a dedicated `word-recap` stream.

Do not post a `deep` word on a weekday. If deep cuts are enabled, use them at most
once per month and label them explicitly.

### Daily post shape

```
🔤 𝗣𝗲𝗿𝘀𝗽𝗶𝗰𝗮𝗰𝗶𝗼𝘂𝘀
🔊 /ˌpɜːspɪˈkeɪʃəs/

📖 adjective · having a ready insight into things; shrewd

💬 "..." — Middlemarch, George Eliot

📝 Synonyms: shrewd; astute; discerning

core · day 42
```

Rules:

* Never more than four sections plus footer.
* No "learn this word" or streak-shaming language.
* Keep the word itself unlinked; no external links in the daily post.
* Example attribution is mandatory when an example is shown.
* If no example: omit the section rather than inventing one.

### Interaction

Phase 2 (after daily posts are stable):

* React 📚 = "I knew it", 🌱 = "new to me", 🔁 = "bring it back later".
  Map reactions to `FeedbackRecord` (`Kind: "reaction"`, score +1 / 0 / +0.5) via
  the existing `RecordFeedback` path. Add a reaction handler in the Matrix layer;
  deduplicate per user/item.
* Reply prompt in the post: "Use it in a sentence — best reply gets featured
  Sunday." This is the main community hook; keep it one line.
* Sunday recap: list the week's words, one quiz sentence with the word blanked,
  and one featured community sentence (moderators pick).
* Monthly: a poll "too easy / just right / too hard" to tune the tier mix.

Do not add points, leaderboards, or public per-user stats. The room is a reading
club, not a game.

### Variety and safety rules

* Avoid the same `semantic_field` on consecutive days when possible; keep a
  `lastSemanticField` in stream progress and skip one duplicate per pick.
* Avoid the same POS three days running.
* Exclude `register == "archaic"` from weekdays unless the definition is
  immediately transparent.
* Deep-tier words must be manually spot-checked before scheduling; a small
  `denylist` in `known_words.txt` is enough.
* Keep a manual `never-show` path for complaints; it already exists.

### Metrics to watch

* reaction rate per post (target: >10% of room members)
* reply rate (target: >=1 sentence reply per week)
* Sunday quiz participation
* `🌱` share (if >70%, difficulty is too high; if <10%, too low)
* manual `feedback` scores from moderators

Tune by shifting the core/extended mix, not by rewriting the CSV.

---

## 4. Tests and acceptance

Unit tests:

* `internal/feeds/corpus_test.go`
  * header-based pool parsing (word/pos/definition/example mapping)
  * legacy positional parsing unchanged
  * `prefer_source_metadata` precedence
  * min/max frequency 0 keeps rows with `Frequency == 0`
* `internal/app/app_test.go`
  * rendered body has one Definition, one Example sentence, attribution line
  * no `meaning` duplication
  * deep footer only for deep tier
  * posting succeeds with no example and no AI key
* `internal/selection/selection_test.go`
  * `PickForward` advances in sorted order and skips seen items
  * wrap-at-end behaviour

Integration checks:

```sh
go test ./...
go vet ./...

# dry-run the source without posting
# (use the management/test harness used by the repo; verify candidate count is 20000
#  and the first ten titles are core/difficulty 2-3)

# in a test room
next word-of-the-day   # row 1
next word-of-the-day   # row 2, no repeat
history word-of-the-day 5
```

Manual QA:

* 14 consecutive posts in a test room. Check for: duplicate definitions, missing
  attributions, IPA garbage, same-POS runs, any word that feels like jargon.
* Confirm no sentence-generation request is made for rows with `example`;
  a metadata-only request for IPA is allowed (Task 6).
* Confirm the old 193 words do not reappear.

Performance: 20k rows is small; parsing + sorting is milliseconds. Do not add a
database for this.

---

## 5. Rollout

1. Land parser + rendering + config behind the existing stream, in a test room.
2. Run 14 days. Collect reaction/reply data and a moderator quality score per
   post (1-5).
3. If median >=4 and no jargon complaints, switch the public room.
4. Enable reactions and Sunday recap after two clean weeks.
5. Revisit the deep tier only after three months; most rooms will never need it.

Rollback: point `path` back to the old `vocab.csv`; no schema migration needed.

---

## 6. Open decisions for the maintainer

* **IPA:** require it (AI or CMUdict) or omit for words without dictionary
  coverage? Recommendation: omit rather than show a bad respelling.
* **Deep cuts:** monthly deep word or none? Recommendation: none for the first
  quarter; the core tier has five years of material.
* **Sunday quiz:** plain text fill-in-the-blank vs Matrix poll. Recommendation:
  plain text until polls are proven in the client set.
* **Room split:** one room for all words vs a separate "word club" room for
  discussion. Recommendation: one room; discussion happens in the same thread.
