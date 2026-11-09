// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestHTMLSourceProducesMultiPartCandidate(t *testing.T) {
	source := HTMLSource{Spec: model.SourceSpec{Kind: "html", Path: filepath.Join("..", "..", "fixtures", "text-a-day.html")}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(candidates))
	}
	if got := len(candidates[0].Messages); got < 2 {
		t.Fatalf("expected multipart post, got %d messages", got)
	}
}
