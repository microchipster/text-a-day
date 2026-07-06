package feeds

import (
	"context"
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestBookSourceSegmentsByChapter(t *testing.T) {
	source := BookSource{Spec: model.SourceSpec{Kind: "book", Path: filepath.Join("..", "..", "fixtures", "book.txt")}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{Progress: map[string]string{"cursor": "0"}})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) < 2 {
		t.Fatalf("expected multiple book segments, got %d", len(candidates))
	}
}
