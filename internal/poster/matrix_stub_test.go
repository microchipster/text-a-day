// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !matrix

package poster

import (
	"context"
	"strings"
	"testing"
)

func TestNewMatrixPosterReturnsHelpfulErrorWithoutBuildTag(t *testing.T) {
	if _, err := NewMatrixPoster(context.Background(), "https://example.org", "token", "@bot:example.org", "pickle", "room", t.TempDir(), nil); err == nil {
		t.Fatal("expected error")
	} else if !strings.Contains(err.Error(), "matrix tag") {
		t.Fatalf("unexpected error: %v", err)
	}
}
