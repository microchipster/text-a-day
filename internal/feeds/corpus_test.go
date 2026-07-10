package feeds

import (
	"context"
	"os"
	"path/filepath"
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
