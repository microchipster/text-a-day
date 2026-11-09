// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
	"unicode"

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
		if !validQuoteAttribution(quote, author) {
			continue
		}
		if isDisabled(fields) {
			continue
		}
		itemID := fieldValue(fields, "id")
		if itemID == "" {
			itemID = fmt.Sprintf("%s-%d", baseName(path), i)
		}
		metadata := map[string]string{"author": author, "quote": quote}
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
	if !validQuoteAttribution(quote, author) {
		return model.Candidate{}, false
	}
	metadata["author"] = author
	metadata["quote"] = quote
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
	return "“" + quote + "”\n\n— " + author
}

// ValidQuoteCandidate rejects records whose attribution is missing, generic,
// or merely repeats the quote text.
func ValidQuoteCandidate(candidate model.Candidate) bool {
	author := strings.TrimSpace(candidate.Metadata["author"])
	quote := strings.TrimSpace(candidate.Metadata["quote"])
	if quote == "" {
		quote = candidate.Body
		for _, marker := range []string{"\n\n— ", "\n\n- "} {
			if index := strings.LastIndex(quote, marker); index >= 0 {
				quote = quote[:index]
				break
			}
		}
	}
	if author == "" {
		author = strings.TrimSpace(candidate.Title)
	}
	return validQuoteAttribution(quote, author)
}

func validQuoteAttribution(quote, author string) bool {
	rawQuote := quote
	rawAuthor := author
	quote = normalizeAttributionText(quote)
	author = normalizeAttributionText(author)
	if quote == "" || author == "" || isPlaceholderAttribution(author) {
		return false
	}
	if quote == author {
		return false
	}
	if len([]rune(author)) >= 4 && (strings.Contains(quote, author) || strings.Contains(author, quote)) {
		return false
	}
	if similarAttributionWords(rawQuote, rawAuthor) {
		return false
	}
	return !similarAttributionText(quote, author)
}

func similarAttributionWords(left, right string) bool {
	leftWords := attributionWords(left)
	rightWords := attributionWords(right)
	if len(leftWords) == 0 || len(rightWords) == 0 {
		return false
	}
	shorter := leftWords
	longer := rightWords
	if len(rightWords) < len(shorter) {
		shorter, longer = rightWords, leftWords
	}
	matches := 0
	for _, shortWord := range shorter {
		for _, longWord := range longer {
			if len(shortWord) < 4 || len(longWord) < 4 {
				continue
			}
			prefix := 0
			for prefix < len(shortWord) && prefix < len(longWord) && shortWord[prefix] == longWord[prefix] {
				prefix++
			}
			if prefix >= 3 {
				matches++
				break
			}
		}
	}
	return matches > 0 && matches*3 >= len(shorter)*2
}

func attributionWords(value string) []string {
	return strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func normalizeAttributionText(value string) string {
	var normalized strings.Builder
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			normalized.WriteRune(r)
		}
	}
	return normalized.String()
}

func isPlaceholderAttribution(value string) bool {
	switch value {
	case "unknown", "anonymous", "anon", "unattributed", "nonauthor", "none", "null", "na", "notavailable", "notspecified":
		return true
	default:
		return len([]rune(value)) < 2
	}
}

func similarAttributionText(left, right string) bool {
	leftRunes := []rune(left)
	rightRunes := []rune(right)
	longer := len(leftRunes)
	if len(rightRunes) > longer {
		longer = len(rightRunes)
	}
	if longer < 8 {
		return false
	}
	return attributionDistance(leftRunes, rightRunes)*4 <= longer
}

func attributionDistance(left, right []rune) int {
	previous := make([]int, len(right)+1)
	current := make([]int, len(right)+1)
	for j := range previous {
		previous[j] = j
	}
	for i, leftRune := range left {
		current[0] = i + 1
		for j, rightRune := range right {
			cost := 0
			if leftRune != rightRune {
				cost = 1
			}
			current[j+1] = minDistance(current[j]+1, previous[j+1]+1, previous[j]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(right)]
}

func minDistance(values ...int) int {
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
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
