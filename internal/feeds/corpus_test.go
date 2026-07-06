package feeds

import (
	"context"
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
