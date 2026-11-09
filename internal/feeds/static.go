// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"errors"

	"textaday/internal/model"
)

type StaticSource struct {
	Spec  model.SourceSpec
	Items []model.Candidate
}

func (s *StaticSource) Describe() string { return "static" }

func (s *StaticSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if len(s.Items) == 0 {
		return nil, state, errors.New("static source has no items")
	}
	for i := range s.Items {
		s.Items[i].Weight += s.Spec.WeightBias
		if s.Items[i].StreamID == "" {
			s.Items[i].StreamID = state.StreamID
		}
	}
	return append([]model.Candidate(nil), s.Items...), state, nil
}
