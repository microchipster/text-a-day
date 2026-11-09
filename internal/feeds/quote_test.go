// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	server := httptest.NewServer(http.FileServer(http.Dir(filepath.Dir(path))))
	defer server.Close()
	source := QuoteSource{Spec: model.SourceSpec{Kind: "quote_text", Path: server.URL + "/quotes.txt"}}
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

func TestQuoteSourceParsesHeaderCSVCorpus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quotes.csv")
	content := strings.Join([]string{
		"quote,author,category",
		"\"You know you're in love when you can't fall asleep because reality is finally better than your dreams.\",Dr. Seuss,love",
		"\"Darkness cannot drive out darkness: only light can do that.\",\"Martin Luther King Jr., A Testament of Hope: The Essential Writings and Speeches\",inspirational",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	source := QuoteSource{Spec: model.SourceSpec{Kind: "quote_text", Path: path}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(candidates))
	}
	if got := candidates[0].Title; got != "Dr. Seuss" {
		t.Fatalf("unexpected title %q", got)
	}
	if got := candidates[0].Metadata["category"]; got != "love" {
		t.Fatalf("unexpected category %q", got)
	}
	if got := candidates[1].Title; !strings.Contains(got, "Martin Luther King Jr.") {
		t.Fatalf("unexpected second title %q", got)
	}
	if got := candidates[1].Body; !strings.Contains(got, "Darkness cannot drive out darkness") {
		t.Fatalf("unexpected second body %q", got)
	}
}

func TestQuoteSourceSkipsMissingAndRepeatedAttribution(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quotes.txt")
	content := strings.Join([]string{
		"id: exact",
		"quote: Anger is ugliness!",
		"author: anger is ugliness!",
		"",
		"---",
		"",
		"id: similar",
		"quote: Angry is ugly",
		"author: anger is ugliness!",
		"",
		"---",
		"",
		"id: missing",
		"quote: A useful quote.",
		"author: Unknown",
		"",
		"---",
		"",
		"id: good",
		"quote: The future depends on what you do today.",
		"author: Mahatma Gandhi",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}

	source := QuoteSource{Spec: model.SourceSpec{Kind: "quote_text", Path: path}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 1 || candidates[0].ItemID != "good" {
		t.Fatalf("unexpected attributable candidates: %+v", candidates)
	}
	if !strings.Contains(candidates[0].Body, "“The future depends") || !strings.Contains(candidates[0].Body, "— Mahatma Gandhi") {
		t.Fatalf("unexpected quote formatting: %q", candidates[0].Body)
	}
}
