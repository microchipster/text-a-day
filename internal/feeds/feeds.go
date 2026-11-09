// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"fmt"
	"strings"

	"textaday/internal/model"
)

type Source interface {
	Candidates(ctx context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error)
	Describe() string
}

type Factory interface {
	Build(spec model.SourceSpec) (Source, error)
}

func NormalizeKind(kind string) string {
	return strings.ToLower(strings.TrimSpace(kind))
}

func UnknownKindError(kind string) error {
	return fmt.Errorf("unsupported source kind %q", kind)
}
