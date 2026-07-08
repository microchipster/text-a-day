package feeds

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"sort"
	"strings"

	"textaday/internal/model"
)

type QuoteSource struct {
	Spec model.SourceSpec
}

func (q *QuoteSource) Describe() string { return q.Spec.Kind }

func (q *QuoteSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	path := q.Spec.Path
	if path == "" {
		return nil, state, fmt.Errorf("%s source missing path", q.Spec.Kind)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, state, err
	}
	items, err := parseQuoteCorpus(string(raw), path, q.Spec.WeightBias)
	if err != nil {
		return nil, state, err
	}
	if q.Spec.Limit > 0 && len(items) > q.Spec.Limit {
		items = items[:q.Spec.Limit]
	}
	return items, state, nil
}

func parseQuoteCorpus(raw, path string, weightBias float64) ([]model.Candidate, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("quote source %s is empty", path)
	}
	if looksLikeQuoteBlocks(trimmed) {
		return parseQuoteBlocks(trimmed, path, weightBias)
	}
	return parseQuoteCSV(trimmed, path, weightBias)
}

func looksLikeQuoteBlocks(raw string) bool {
	if strings.Contains(raw, "\n---\n") || strings.HasPrefix(strings.TrimSpace(raw), "id:") {
		return true
	}
	if strings.Contains(raw, "\nquote:") || strings.Contains(raw, "\nauthor:") {
		return true
	}
	return false
}

func parseQuoteBlocks(raw, path string, weightBias float64) ([]model.Candidate, error) {
	lines := strings.Split(raw, "\n")
	blocks := splitBlocks(lines)
	items := make([]model.Candidate, 0, len(blocks))
	for i, block := range blocks {
		fields := parseFields(block)
		quote := fieldValue(fields, "quote", "text", "body")
		author := fieldValue(fields, "author", "by")
		if quote == "" || author == "" {
			continue
		}
		if isDisabled(fields) {
			continue
		}
		itemID := fieldValue(fields, "id")
		if itemID == "" {
			itemID = fmt.Sprintf("%s-%d", baseName(path), i)
		}
		metadata := map[string]string{"author": author}
		for _, key := range sortedKeys(fields) {
			if key == "quote" || key == "text" || key == "body" || key == "author" || key == "by" {
				continue
			}
			metadata[key] = fields[key]
		}
		body := formatQuoteBody(quote, author)
		items = append(items, model.Candidate{SourceID: path, ItemID: itemID, Title: author, Body: body, Weight: 1 + weightBias, Metadata: metadata})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("quote source %s has no usable entries", path)
	}
	return items, nil
}

func parseQuoteCSV(raw, path string, weightBias float64) ([]model.Candidate, error) {
	reader := csv.NewReader(strings.NewReader(raw))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	items := make([]model.Candidate, 0, len(records))
	for i, record := range records {
		if len(record) == 0 {
			continue
		}
		itemID := strings.TrimSpace(field(record, 0))
		if itemID == "" {
			itemID = fmt.Sprintf("%s-%d", baseName(path), i)
		}
		quote := field(record, 1)
		author := field(record, 2)
		if quote == "" || author == "" {
			continue
		}
		items = append(items, model.Candidate{SourceID: path, ItemID: itemID, Title: author, Body: formatQuoteBody(quote, author), Weight: 1 + weightBias, Metadata: map[string]string{"author": author}})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("quote source %s has no usable entries", path)
	}
	return items, nil
}

func splitBlocks(lines []string) [][]string {
	blocks := make([][]string, 0)
	current := make([]string, 0, len(lines))
	flush := func() {
		if len(current) > 0 {
			blocks = append(blocks, append([]string(nil), current...))
			current = current[:0]
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			flush()
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()
	return blocks
}

func parseFields(lines []string) map[string]string {
	fields := map[string]string{}
	var lastKey string
	for _, line := range lines {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if lastKey != "" {
				fields[lastKey] = strings.TrimSpace(fields[lastKey] + "\n" + strings.TrimSpace(line))
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		fields[key] = value
		lastKey = key
	}
	return fields
}

func fieldValue(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(fields[strings.ToLower(key)]); value != "" {
			return value
		}
	}
	return ""
}

func isDisabled(fields map[string]string) bool {
	value := strings.ToLower(strings.TrimSpace(fields["active"]))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(fields["enabled"]))
	}
	switch value {
	case "false", "no", "0", "off", "disabled", "skip", "ignored":
		return true
	default:
		return false
	}
}

func formatQuoteBody(quote, author string) string {
	quote = strings.TrimSpace(quote)
	author = strings.TrimSpace(author)
	if quote == "" {
		return author
	}
	if author == "" {
		return quote
	}
	return quote + "\n\n- " + author
}

func baseName(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "quote"
	}
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		path = path[idx+1:]
	}
	if idx := strings.LastIndex(path, "\\"); idx >= 0 {
		path = path[idx+1:]
	}
	if idx := strings.LastIndex(path, "."); idx >= 0 {
		path = path[:idx]
	}
	if path == "" {
		return "quote"
	}
	return path
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
