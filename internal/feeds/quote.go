package feeds

import (
	"context"
	"encoding/csv"
	"fmt"
	"sort"
	"strings"

	"textaday/internal/model"
)

type QuoteSource struct {
	Spec model.SourceSpec
}

func (q *QuoteSource) Describe() string { return q.Spec.Kind }

func (q *QuoteSource) Candidates(ctx context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	path := q.Spec.Path
	if path == "" {
		return nil, state, fmt.Errorf("%s source missing path", q.Spec.Kind)
	}
	raw, err := readSourceBytes(ctx, path)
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
	items, err := parseQuoteCSVRecords(records, path, weightBias)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("quote source %s has no usable entries", path)
	}
	return items, nil
}

func parseQuoteCSVRecords(records [][]string, path string, weightBias float64) ([]model.Candidate, error) {
	if len(records) == 0 {
		return nil, nil
	}
	headers, headerNames := quoteCSVHeaderMap(records[0])
	start := 0
	if headers != nil {
		start = 1
	}
	items := make([]model.Candidate, 0, len(records)-start)
	for i := start; i < len(records); i++ {
		record := records[i]
		if len(record) == 0 {
			continue
		}
		candidate, ok := quoteCSVRecordToCandidate(record, path, i, weightBias, headers, headerNames)
		if !ok {
			continue
		}
		items = append(items, candidate)
	}
	return items, nil
}

func quoteCSVHeaderMap(record []string) (map[string]int, map[int]string) {
	if len(record) == 0 {
		return nil, nil
	}
	indices := map[string]int{}
	names := map[int]string{}
	for i, raw := range record {
		name := normalizeQuoteCSVHeader(raw)
		names[i] = name
		switch name {
		case "id", "item_id", "itemid":
			indices["id"] = i
		case "quote", "text", "body":
			indices["quote"] = i
		case "author", "by", "source":
			indices["author"] = i
		case "category", "tag", "tags":
			indices["category"] = i
		}
	}
	if _, ok := indices["quote"]; !ok {
		return nil, nil
	}
	if _, ok := indices["author"]; !ok {
		return nil, nil
	}
	return indices, names
}

func normalizeQuoteCSVHeader(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.Trim(text, " \t\r\n\"')(")
	text = strings.ReplaceAll(text, " ", "_")
	text = strings.ReplaceAll(text, "-", "_")
	return text
}

func quoteCSVRecordToCandidate(record []string, path string, index int, weightBias float64, headers map[string]int, headerNames map[int]string) (model.Candidate, bool) {
	itemID := ""
	quote := ""
	author := ""
	metadata := map[string]string{}

	if headers != nil {
		if idx, ok := headers["id"]; ok {
			itemID = field(record, idx)
		}
		if idx, ok := headers["quote"]; ok {
			quote = field(record, idx)
		}
		if idx, ok := headers["author"]; ok {
			author = field(record, idx)
		}
		if idx, ok := headers["category"]; ok {
			category := field(record, idx)
			if category != "" {
				metadata["category"] = category
				metadata["tags"] = category
			}
		}
		for i, value := range record {
			if i == headers["id"] || i == headers["quote"] || i == headers["author"] || i == headers["category"] {
				continue
			}
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			key := headerNames[i]
			if key == "" {
				key = fmt.Sprintf("field_%d", i)
			}
			metadata[key] = value
		}
	} else {
		itemID = strings.TrimSpace(field(record, 0))
		quote = field(record, 1)
		author = field(record, 2)
	}

	if itemID == "" {
		itemID = fmt.Sprintf("%s-%d", baseName(path), index)
	}
	if quote == "" || author == "" {
		return model.Candidate{}, false
	}
	metadata["author"] = author
	return model.Candidate{SourceID: path, ItemID: itemID, Title: author, Body: formatQuoteBody(quote, author), Weight: 1 + weightBias, Metadata: metadata}, true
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
