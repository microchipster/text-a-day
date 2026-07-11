package feeds

import (
	"context"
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
	if err := os.WriteFile(corpus, []byte("1,rare,uncommon,An uncommon word.\n2,common,usual,A usual word.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	histogram := filepath.Join(dir, "histogram.csv")
	if err := os.WriteFile(histogram, []byte("word,count\nrare,1\ncommon,100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpus, HistogramPath: histogram, WeightBias: 2}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 || candidates[0].Weight <= candidates[1].Weight {
		t.Fatalf("expected rare word to receive higher weight: %+v", candidates)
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
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: corpus, DictionaryPath: dictionary, RhymePath: rhymes}}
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

func TestWordNetSQLiteDatabaseLoadsDictionaryEntries(t *testing.T) {
	source := CorpusSource{Spec: model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join("..", "..", "fixtures", "vocab.csv"), DictionaryPath: filepath.Join("..", "..", "data", "dictionary.db"), RhymePath: filepath.Join("..", "..", "data", "dictionary.db")}}
	items, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		t.Fatal("expected fixture vocabulary")
	}
	for _, item := range items {
		if item.Metadata["definition"] != "" || item.Metadata["rhymes"] != "" {
			return
		}
	}
	t.Fatal("expected WordNet SQLite enrichment on at least one fixture word")
}
