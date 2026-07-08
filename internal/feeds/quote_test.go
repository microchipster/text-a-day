package feeds

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"textaday/internal/model"
)

func TestQuoteSourceParsesPlaintextCorpus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quotes.txt")
	content := strings.Join([]string{
		"id: q1",
		"quote: First quote.",
		"author: Ada Lovelace",
		"source: notes",
		"tags: science, computing",
		"",
		"---",
		"",
		"id: q2",
		"quote: Second quote.",
		"author: Grace Hopper",
		"active: false",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	source := QuoteSource{Spec: model.SourceSpec{Kind: "quote_text", Path: path}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(candidates))
	}
	if got := candidates[0].Title; got != "Ada Lovelace" {
		t.Fatalf("unexpected title %q", got)
	}
	if got := candidates[0].Body; !strings.Contains(got, "First quote.") || !strings.Contains(got, "Ada Lovelace") {
		t.Fatalf("unexpected body %q", got)
	}
}
