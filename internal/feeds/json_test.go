// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestJSONSourceCandidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "items.json")
	if err := os.WriteFile(path, []byte(`[{"id":"a","title":"A","body":"B"},{"id":"a","title":"A","body":"B"},{"id":"c","title":"C","body":"D"}]`), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	source := JSONSource{Spec: model.SourceSpec{Kind: "json", Path: path, Limit: 2}}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{StreamID: "stream"})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(candidates))
	}
}
