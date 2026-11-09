// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"textaday/internal/model"
)

type JSONSource struct {
	Spec model.SourceSpec
}

func (j *JSONSource) Describe() string { return "json" }

func (j *JSONSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if j.Spec.Path == "" {
		return nil, state, fmt.Errorf("json source missing path")
	}
	raw, err := os.ReadFile(j.Spec.Path)
	if err != nil {
		return nil, state, err
	}
	records, err := decodeJSONRecords(raw)
	if err != nil {
		return nil, state, err
	}
	items := make([]model.Candidate, 0, len(records))
	seen := map[string]struct{}{}
	for i, record := range records {
		candidate := candidateFromJSONRecord(j.Spec, state.StreamID, i, record)
		if candidate.ItemID == "" {
			continue
		}
		fingerprint := strings.ToLower(strings.TrimSpace(candidate.Title + "\n" + candidate.Body))
		if _, ok := seen[fingerprint]; ok {
			continue
		}
		seen[fingerprint] = struct{}{}
		items = append(items, candidate)
		if j.Spec.Limit > 0 && len(items) >= j.Spec.Limit {
			break
		}
	}
	return items, state, nil
}

type jsonRecord map[string]any

func decodeJSONRecords(raw []byte) ([]jsonRecord, error) {
	var items []jsonRecord
	if err := json.Unmarshal(raw, &items); err == nil {
		return items, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	for _, key := range []string{"items", "stories", "records", "entries"} {
		if value, ok := payload[key]; ok {
			if records, ok := value.([]any); ok {
				items = make([]jsonRecord, 0, len(records))
				for _, entry := range records {
					if record, ok := entry.(map[string]any); ok {
						items = append(items, record)
					}
				}
				return items, nil
			}
		}
	}
	return nil, fmt.Errorf("json source expected array or items field")
}

func candidateFromJSONRecord(spec model.SourceSpec, streamID string, index int, record jsonRecord) model.Candidate {
	itemID := jsonString(record, "id")
	if itemID == "" {
		itemID = fmt.Sprintf("%s-%d", strings.TrimSpace(spec.Path), index)
	}
	title := jsonString(record, "title", "name", "headline")
	body := jsonString(record, "body", "summary", "description", "content")
	messages := jsonStringSlice(record, "messages", "snippets")
	if len(messages) == 0 && body != "" {
		messages = []string{body}
	}
	tags := jsonStringSlice(record, "tags")
	weight := 1.0 + spec.WeightBias
	if value, ok := record["weight"]; ok {
		weight = jsonFloat(value, weight)
	}
	metadata := map[string]string{}
	if rawMeta, ok := record["metadata"].(map[string]any); ok {
		for key, value := range rawMeta {
			metadata[key] = fmt.Sprint(value)
		}
	}
	keys := make([]string, 0, len(record))
	for key := range record {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := metadata[key]; ok {
			continue
		}
		switch key {
		case "metadata", "messages", "snippets":
			continue
		default:
			metadata[key] = fmt.Sprint(record[key])
		}
	}
	if streamID == "" {
		streamID = spec.Path
	}
	return model.Candidate{StreamID: streamID, SourceID: spec.Path, ItemID: itemID, Title: title, Body: body, Messages: messages, Tags: tags, Weight: weight, Metadata: metadata}
}

func jsonString(record jsonRecord, keys ...string) string {
	for _, key := range keys {
		if value, ok := record[key]; ok {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" && text != "<nil>" {
				return text
			}
		}
	}
	return ""
}

func jsonStringSlice(record jsonRecord, keys ...string) []string {
	for _, key := range keys {
		value, ok := record[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case []any:
			out := make([]string, 0, len(typed))
			for _, item := range typed {
				if text := strings.TrimSpace(fmt.Sprint(item)); text != "" && text != "<nil>" {
					out = append(out, text)
				}
			}
			if len(out) > 0 {
				return out
			}
		case []string:
			return append([]string(nil), typed...)
		case string:
			parts := strings.FieldsFunc(typed, func(r rune) bool { return r == '\n' || r == '|' || r == ';' })
			out := make([]string, 0, len(parts))
			for _, part := range parts {
				if text := strings.TrimSpace(part); text != "" {
					out = append(out, text)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

func jsonFloat(value any, fallback float64) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case json.Number:
		if parsed, err := typed.Float64(); err == nil {
			return parsed
		}
	}
	return fallback
}
