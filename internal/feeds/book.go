// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	"textaday/internal/model"
)

type BookSource struct {
	Spec model.SourceSpec
}

func (b *BookSource) Describe() string { return "book" }

func (b *BookSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if b.Spec.Path == "" {
		return nil, state, fmt.Errorf("book source missing path")
	}
	raw, err := os.ReadFile(b.Spec.Path)
	if err != nil {
		return nil, state, err
	}
	segments := segmentText(string(raw))
	start := 0
	if v, ok := state.Progress["cursor"]; ok && v != "" {
		start = atoiSafe(v)
	}
	if start >= len(segments) {
		start = 0
	}
	items := make([]model.Candidate, 0, len(segments)-start)
	for i := start; i < len(segments); i++ {
		segment := segments[i]
		if strings.TrimSpace(segment) == "" {
			continue
		}
		items = append(items, model.Candidate{
			SourceID: b.Spec.Path,
			ItemID:   fmt.Sprintf("%s:%d", b.Spec.Path, i),
			Title:    fmt.Sprintf("Bite %d", i+1),
			Body:     segment,
			Weight:   1 + b.Spec.WeightBias,
			Metadata: map[string]string{"cursor": fmt.Sprintf("%d", i), "chapter": chapterHint(segment)},
		})
	}
	state.Progress = ensureMap(state.Progress)
	state.Progress["cursor"] = fmt.Sprintf("%d", start)
	return items, state, nil
}

func segmentText(raw string) []string {
	lines := strings.Split(raw, "\n")
	segments := make([]string, 0, len(lines)/4+1)
	var current []string
	flush := func() {
		segment := strings.TrimSpace(strings.Join(current, "\n"))
		if segment != "" {
			segments = append(segments, segment)
		}
		current = current[:0]
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(current) > 0 {
				flush()
			}
			continue
		}
		if isChapterHeading(trimmed) && len(current) > 0 {
			flush()
		}
		current = append(current, trimmed)
	}
	flush()
	if len(segments) == 0 {
		segments = []string{strings.TrimSpace(raw)}
	}
	return segments
}

func isChapterHeading(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	if strings.HasPrefix(lower, "chapter ") || strings.HasPrefix(lower, "chapter") {
		return true
	}
	if len(line) <= 60 && strings.Count(line, " ") <= 8 {
		upper := 0
		for _, r := range line {
			if unicode.IsLetter(r) && unicode.IsUpper(r) {
				upper++
			}
		}
		if upper > 0 && upper >= len(line)/4 {
			return true
		}
	}
	return strings.HasPrefix(lower, "#")
}

func chapterHint(segment string) string {
	first := strings.TrimSpace(segment)
	if idx := strings.Index(first, "\n"); idx >= 0 {
		first = first[:idx]
	}
	if len(first) > 64 {
		first = first[:64]
	}
	return first
}

func ensureMap(in map[string]string) map[string]string {
	if in != nil {
		return in
	}
	return map[string]string{}
}

func atoiSafe(text string) int {
	value := 0
	for _, r := range text {
		if r < '0' || r > '9' {
			break
		}
		value = value*10 + int(r-'0')
	}
	return value
}
