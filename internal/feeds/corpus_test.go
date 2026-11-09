// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"textaday/internal/model"
)

func TestWordEnrichmentJSONPreservesPronunciationAndPartOfSpeech(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dictionary.json")
	if err := os.WriteFile(path, []byte(`{"Example":{"definition":"a sample","part_of_speech":"noun","pronunciation":"/ɪɡˈzæmpəl/"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := loadWordEnrichment(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	entry := entries["example"]
	if entry.Pronunciation != "/ɪɡˈzæmpəl/" || len(entry.DefinitionTypes) != 1 || entry.DefinitionTypes[0] != "noun" {
		t.Fatalf("JSON enrichment not preserved: %#v", entry)
	}
}

func TestCorpusSourceSkipsKnownVocabWords(t *testing.T) {
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join("..", "..", "fixtures", "vocab.csv"), KnownWordsPath: filepath.Join("..", "..", "fixtures", "known_words.txt")}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(candidates))
	}
}

func TestIsNumericOrInvalidWordRejectsNumberWordsAndShortWords(t *testing.T) {
	for _, word := range []string{"140th", "1st", "3-d", "100", "11-plus", "2 chronicles", "II Chronicles", "𝟭𝟲𝟱𝘁𝗵", "1940s", "1940's", "1950s", "hundred-and-sixty-fifth", "one thousand", "thirty-five", "twenty", "ox", "go", "to", "in", "a", "i"} {
		if !isNumericOrInvalidWord(word) {
			t.Fatalf("expected %q to be rejected", word)
		}
	}
	for _, word := range []string{"lucid", "serendipity", "state-of-the-art", "happy-go-lucky", "absent-minded", "well-being", "ivory", "forty-niner", "quartet", "cat"} {
		if isNumericOrInvalidWord(word) {
			t.Fatalf("expected %q to be kept", word)
		}
	}
}

func TestCleanWordListDropsNumericJunk(t *testing.T) {
	kept := cleanWordList([]string{"hundred-and-sixty-fifth", "helpful", "19th century", "warm", "go"})
	if strings.Join(kept, ",") != "helpful,warm" {
		t.Fatalf("unexpected cleaned list: %#v", kept)
	}
}

func TestCorpusSourceSkipsNumericAndOrdinalWords(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "vocab.csv")
	if err := os.WriteFile(corpus, []byte("1,140th,ordinal,The 140th item.\n2,1st,first,The first item.\n3,3-d,three-dimensional,3-d shape.\n4,100,hundred,One hundred.\n5,11-plus,exam,The 11-plus examination.\n6,2 chronicles,book,Genealogies.\n7,II Chronicles,book,Genealogies.\n8,lucid,clear,A lucid mind.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpus}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected only 1 non-numeric candidate (lucid), got %d: %+v", len(candidates), candidates)
	}
	if candidates[0].Title != "lucid" {
		t.Fatalf("expected candidate title 'lucid', got %q", candidates[0].Title)
	}
}

func TestCorpusSourceUsesWordHistogramForBias(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "vocab.csv")
	if err := os.WriteFile(corpus, []byte("1,useful,important,A useful word.\n2,common,usual,A usual word.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	histogram := filepath.Join(dir, "histogram.csv")
	if err := os.WriteFile(histogram, []byte("word,count\nuseful,1\ncommon,100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dictionary := filepath.Join(dir, "wordnet.json")
	if err := os.WriteFile(dictionary, []byte(`{"useful":{"definition":"worth using","etymology":"from useful","synonyms":["helpful"],"examples":["A useful tool."],"translations":["French: utile"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: server.URL + "/vocab.csv", HistogramPath: server.URL + "/histogram.csv", DictionaryPath: server.URL + "/wordnet.json", WeightBias: 2}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 || candidates[0].Weight <= candidates[1].Weight {
		t.Fatalf("expected enriched useful word to outrank familiar common word: %+v", candidates)
	}
}

func TestVocabularyWeightBiasForMultiWordSubwords(t *testing.T) {
	histogram := map[string]float64{"plan": 2, "punch": 80, "common": 100}
	plain := map[string]float64{}
	bias := 2.0

	makeCandidate := func(title string) model.Candidate {
		return model.Candidate{Title: title, Weight: 1, Metadata: map[string]string{"word": title}}
	}

	single := vocabularyWeight(makeCandidate("monarch"), histogram, bias)
	singlePlain := vocabularyWeight(makeCandidate("monarch"), plain, bias)
	if single != singlePlain {
		t.Fatalf("single-word candidate should use only its own histogram count: %v vs %v", single, singlePlain)
	}

	common := vocabularyWeight(makeCandidate("planter's punch"), histogram, bias)
	commonPlain := vocabularyWeight(makeCandidate("planter's punch"), plain, bias)
	if common >= commonPlain {
		t.Fatalf("multi-word candidate with common subwords should be downweighted: %v vs %v", common, commonPlain)
	}

	rare := vocabularyWeight(makeCandidate("xylopic quirk"), histogram, bias)
	rarePlain := vocabularyWeight(makeCandidate("xylopic quirk"), plain, bias)
	if rare != rarePlain {
		t.Fatalf("multi-word candidate with rare subwords should be unweighted: %v vs %v", rare, rarePlain)
	}
}

func TestCorpusSourceAddsDictionaryAndRhymeEnrichment(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "vocab.csv")
	if err := os.WriteFile(corpus, []byte("1,sonder,\"the realization that others have inner lives\",\"I felt sonder on the train.\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dictionary := filepath.Join(dir, "wordnet.json")
	if err := os.WriteFile(dictionary, []byte(`{"sonder":{"definition":"awareness of other minds","etymology":"coined in modern English","synonyms":["empathy"],"examples":["The poem captures sonder."],"translations":["French: conscience"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rhymes := filepath.Join(dir, "cmudict-rhymes.json")
	if err := os.WriteFile(rhymes, []byte(`{"sonder":["ponder","wander"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: server.URL + "/vocab.csv", DictionaryPath: server.URL + "/wordnet.json", RhymePath: server.URL + "/cmudict-rhymes.json"}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	item := items[0]
	if item.Metadata["definition"] != "awareness of other minds" || item.Metadata["rhymes"] != "ponder, wander" {
		t.Fatalf("unexpected enrichment: %#v", item.Metadata)
	}
	if !strings.Contains(item.Body, "The poem captures sonder.") {
		t.Fatalf("body lacks example: %q", item.Body)
	}
}

func TestCorpusSourceAddsDictionaryOnlyCandidates(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "vocab.csv")
	if err := os.WriteFile(corpus, []byte("1,serendipity,a happy accident,The find felt serendipitous.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dictionary := filepath.Join(dir, "wordnet.json")
	if err := os.WriteFile(dictionary, []byte(`{
  "ephemeral":{"definition":"lasting for a short time","synonyms":["brief"]},
  "luminous":{"definition":"full of or giving off light","synonyms":["bright"]}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpus, DictionaryPath: dictionary, Limit: 3}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items, want CSV item plus two dictionary items: %+v", len(items), items)
	}
	if items[1].ItemID != "dictionary:ephemeral" || items[2].ItemID != "dictionary:luminous" {
		t.Fatalf("dictionary candidates not stable or sorted: %+v", items)
	}
	if items[1].Metadata["definition"] != "lasting for a short time" {
		t.Fatalf("dictionary metadata missing: %#v", items[1].Metadata)
	}
}

func TestWordNetSQLiteDatabaseLoadsDictionaryEntries(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "dictionary.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table dictionary(word text, part_of_speech text, definition text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table thesaurus(word text, synonyms text, antonyms text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table word_variants(word text, stress_syllables text, last_syllable text, last_two_syllables text, last_three_syllables text, has_definition integer)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into dictionary(word, part_of_speech, definition) values ('serendipity', 'n', 'happy accident')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into thesaurus(word, synonyms, antonyms) values ('serendipity', 'fluke, chance', 'misfortune')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into word_variants(word, stress_syllables, last_syllable, last_two_syllables, last_three_syllables, has_definition) values ('serendipity', 'S EH1 R AH0 N D IH0 P IH2 T IY0', 'ITY', 'IPITY', 'DIPITY', 1), ('chance', '', 'ANCE', 'IPITY', 'DIPITY', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join("..", "..", "fixtures", "vocab.csv"), DictionaryPath: dbPath, RhymePath: dbPath}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		t.Fatal("expected fixture vocabulary")
	}
	for _, item := range items {
		if item.Title == "serendipity" {
			if item.Metadata["definition"] == "" || item.Metadata["definition_types"] != "n" || item.Metadata["pronunciation"] == "" || item.Metadata["rhymes"] == "" {
				t.Fatalf("incomplete SQLite enrichment: %#v", item.Metadata)
			}
			return
		}
	}
	t.Fatal("expected serendipity fixture word")
}

func TestWordNetSQLiteDatabaseMatchesPoetAssistantEntries(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dictionary.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`create table dictionary(word text, part_of_speech text, definition text)`,
		`create table thesaurus(word text, word_type text, synonyms text, antonyms text)`,
		`create table word_variants(word text, variant_number integer, stress_syllables text, last_syllable text, last_two_syllables text, last_three_syllables text, has_definition integer)`,
		`insert into dictionary(word, part_of_speech, definition) values ('ameliorate', 'v', 'get better'), ('ameliorate', 'v', 'to make better')`,
		`insert into thesaurus(word, word_type, synonyms, antonyms) values ('ameliorate', 'VERB', 'meliorate,change,alter,amend,improve,better,modify', 'worsen'), ('ameliorate', 'VERB', 'meliorate,change state,turn,improve,better', 'worsen')`,
		`insert into word_variants(word, variant_number, stress_syllables, last_syllable, last_two_syllables, last_three_syllables, has_definition) values ('ameliorate', 1, 'IY1 L IY0 E R EY2 T', 'EYT', 'EREYT', 'IYLYEREYT', 1), ('accelerate', 1, NULL, 'EYT', 'EREYT', NULL, 1)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	corpusPath := filepath.Join(dir, "vocab.csv")
	if err := os.WriteFile(corpusPath, []byte("1,ameliorate,to make something better,Good habits ameliorate rough days.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dbPath, RhymePath: dbPath}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want one: %+v", len(items), items)
	}
	item := items[0]
	if !strings.Contains(item.Metadata["synonyms"], "improve") || item.Metadata["antonyms"] != "worsen" {
		t.Fatalf("Poet Assistant thesaurus rows not merged: %#v", item.Metadata)
	}
	if item.Metadata["definition_types"] != "v; v" {
		t.Fatalf("dictionary part-of-speech rows not merged: %#v", item.Metadata)
	}
	if item.Metadata["pronunciation"] != "IY1 L IY0 E R EY2 T" {
		t.Fatalf("dictionary pronunciation not loaded: %#v", item.Metadata)
	}
	if !strings.Contains(item.Metadata["rhymes"], "accelerate") {
		t.Fatalf("Poet Assistant rhyme columns not merged: %#v", item.Metadata)
	}
}

func TestProperNounAndBiographicalFiltering(t *testing.T) {
	for _, proper := range []string{
		"German sociologist and pioneer of the analytic method in sociology (1864-1920)",
		"United States abstract painter (born in Russia) (1881-1961)",
		"a city in western Germany near the Dutch and Belgian borders; formerly it was Charlemagne's northern capital",
		"Finnish architect and designer of furniture (1898-1976)",
		"the capital of France on the Seine river",
		"a river in northern England",
		"an island in the Aegean Sea",
		"English poet (1865-1939)",
		"President of the United States",
		"(Greek mythology) the goddess of wisdom",
	} {
		if !isProperNounOrBiographicalDefinition(proper) {
			t.Fatalf("expected definition %q to be identified as proper/biographical", proper)
		}
	}

	for _, common := range []string{
		"a warm dry wind that blows down the northern slopes of the Alps",
		"the realization that others have inner lives",
		"to make something better or more tolerable",
		"full of or shedding light; bright or shining",
		"a deep prolonged loud noise",
		"a happy or beneficial event that happens by chance",
	} {
		if isProperNounOrBiographicalDefinition(common) {
			t.Fatalf("expected common definition %q NOT to be biographical", common)
		}
	}

	for _, phrase := range []string{"max weber", "current of air", "new york", "stephen king", "united states"} {
		if !isMultiWordPhrase(phrase) {
			t.Fatalf("expected phrase %q to be multi-word", phrase)
		}
	}

	for _, single := range []string{"foehn", "sonder", "ameliorate", "luminous", "bellow", "serendipity", "state-of-the-art"} {
		if isMultiWordPhrase(single) {
			t.Fatalf("expected single word %q NOT to be multi-word phrase", single)
		}
	}
}

func TestCorpusSourceSkipsMultiWordAndProperNounCandidates(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "vocab.csv")
	csvContent := "1,max weber,sociologist,German sociologist (1864-1920)\n" +
		"2,current of air,wind,a flow of air\n" +
		"3,aachen,city,a city in western Germany\n" +
		"4,foehn,wind,a warm dry wind that blows down the northern slopes of the Alps\n" +
		"5,serendipity,luck,a happy accident\n"
	if err := os.WriteFile(corpus, []byte(csvContent), 0o600); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpus}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected exactly 2 valid candidates (foehn, serendipity), got %d: %+v", len(candidates), candidates)
	}
	if candidates[0].Title != "foehn" || candidates[1].Title != "serendipity" {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}
}

func TestWordNetSQLiteStemsTableEnrichment(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dictionary.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`create table dictionary(word text, part_of_speech text, definition text)`,
		`create table stems(word text, google_ngram_frequency integer)`,
		`insert into dictionary(word, part_of_speech, definition) values ('foehn', 'n', 'a warm dry wind'), ('max weber', 'n', 'German sociologist (1864-1920)'), ('obscure_word', 'n', 'rare word')`,
		`insert into stems(word, google_ngram_frequency) values ('foehn', 5000), ('max weber', 0), ('obscure_word', 0)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	enrichment, err := loadSQLiteWordEnrichment(dbPath)
	if err != nil {
		t.Fatalf("load enrichment: %v", err)
	}
	if _, ok := enrichment["foehn"]; !ok {
		t.Fatal("expected foehn in enrichment")
	}
	if _, ok := enrichment["max weber"]; ok {
		t.Fatal("expected max weber to be excluded from enrichment")
	}
	if _, ok := enrichment["obscure_word"]; ok {
		t.Fatal("expected zero-frequency stem to be excluded from enrichment")
	}
}

func TestLocalPoetAssistantDatabaseEnrichesAmeliorate(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot determine home directory: %v", err)
	}
	dbPath := filepath.Join(home, ".config", "text-a-day", "dictionary.db")
	if _, err := os.Stat(dbPath); err != nil {
		t.Skipf("local dictionary database unavailable at %s: %v", dbPath, err)
	}

	source := CorpusSource{Spec: model.SourceSpec{
		Kind:           "vocab_csv",
		Path:           filepath.Join("..", "..", "fixtures", "vocab.csv"),
		DictionaryPath: dbPath,
		RhymePath:      dbPath,
	}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("load local dictionary database: %v", err)
	}
	for _, item := range items {
		if strings.EqualFold(item.Title, "ameliorate") {
			if !strings.Contains(item.Metadata["synonyms"], "improve") {
				t.Fatalf("local thesaurus data missing: %#v", item.Metadata)
			}
			if item.Metadata["rhymes"] == "" {
				t.Fatalf("local rhyme data missing: %#v", item.Metadata)
			}
			return
		}
	}
	t.Fatal("local vocabulary fixture did not contain ameliorate")
}
