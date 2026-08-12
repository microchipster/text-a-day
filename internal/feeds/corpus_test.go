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
	if _, err := db.Exec(`create table dictionary(word text, definition text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table thesaurus(word text, synonyms text, antonyms text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table word_variants(word text, last_syllable text, last_two_syllables text, last_three_syllables text, has_definition integer)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into dictionary(word, definition) values ('serendipity', 'happy accident')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into thesaurus(word, synonyms, antonyms) values ('serendipity', 'fluke, chance', 'misfortune')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into word_variants(word, last_syllable, last_two_syllables, last_three_syllables, has_definition) values ('serendipity', 'ITY', 'IPITY', 'DIPITY', 1), ('chance', 'ANCE', 'IPITY', 'DIPITY', 1)`); err != nil {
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
			if item.Metadata["definition"] == "" || item.Metadata["rhymes"] == "" {
				t.Fatalf("incomplete SQLite enrichment: %#v", item.Metadata)
			}
			return
		}
	}
	t.Fatal("expected serendipity fixture word")
}
