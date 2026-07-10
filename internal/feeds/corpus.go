package feeds

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"textaday/internal/model"
)

type CorpusSource struct {
	Spec model.SourceSpec
}

func (c *CorpusSource) Describe() string { return c.Spec.Kind }

func (c *CorpusSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	path := c.Spec.Path
	if path == "" {
		return nil, state, fmt.Errorf("%s source missing path", c.Spec.Kind)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, state, err
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, state, err
	}
	skipWords := loadSkipWords(c.Spec.KnownWordsPath, c.Spec.ExcludedPath)
	histogram := loadWordHistogram(c.Spec.HistogramPath)
	items := make([]model.Candidate, 0, len(records))
	for i, record := range records {
		if len(record) == 0 {
			continue
		}
		candidate := c.recordToCandidate(i, record)
		if candidate.ItemID == "" {
			continue
		}
		if shouldSkipCorpusCandidate(candidate, skipWords, c.Spec.Kind) {
			continue
		}
		if NormalizeKind(c.Spec.Kind) == "vocab_csv" || NormalizeKind(c.Spec.Kind) == "vocab" {
			candidate.Weight = vocabularyWeight(candidate, histogram, c.Spec.WeightBias)
		}
		items = append(items, candidate)
		if c.Spec.Limit > 0 && len(items) >= c.Spec.Limit {
			break
		}
	}
	return items, state, nil
}

func vocabularyWeight(candidate model.Candidate, histogram map[string]float64, bias float64) float64 {
	count := histogram[normalizeWord(candidate.Title)]
	if count < 0 {
		count = 0
	}
	// Lower observed frequency gets a modest boost without making selection deterministic.
	return 1 + bias/(1+math.Log1p(count))
}

func loadWordHistogram(path string) map[string]float64 {
	result := map[string]float64{}
	if path == "" {
		return result
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return result
	}
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		var object map[string]float64
		if json.Unmarshal(raw, &object) == nil {
			for word, count := range object {
				result[normalizeWord(word)] = count
			}
			return result
		}
		var records []struct {
			Word  string  `json:"word"`
			Count float64 `json:"count"`
		}
		if json.Unmarshal(raw, &records) == nil {
			for _, record := range records {
				result[normalizeWord(record.Word)] = record.Count
			}
		}
		return result
	}
	reader := csv.NewReader(strings.NewReader(string(raw)))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return result
	}
	for index, record := range records {
		if len(record) < 2 {
			continue
		}
		if index == 0 && strings.EqualFold(strings.TrimSpace(record[0]), "word") {
			continue
		}
		count, err := strconv.ParseFloat(strings.TrimSpace(record[1]), 64)
		if err == nil {
			result[normalizeWord(record[0])] = count
		}
	}
	return result
}

func (c *CorpusSource) recordToCandidate(index int, record []string) model.Candidate {
	kind := NormalizeKind(c.Spec.Kind)
	itemID := strings.TrimSpace(record[0])
	if itemID == "" {
		itemID = filepath.Base(c.Spec.Path) + fmt.Sprintf("-%d", index)
	}
	switch kind {
	case "quote_csv", "quote":
		quote := field(record, 1)
		author := field(record, 2)
		return model.Candidate{SourceID: c.Spec.Path, ItemID: itemID, Title: author, Body: quote, Weight: 1 + c.Spec.WeightBias, Metadata: map[string]string{"author": author}}
	case "vocab_csv", "vocab":
		word := field(record, 1)
		meaning := field(record, 2)
		sentence := field(record, 3)
		body := strings.TrimSpace(strings.Join([]string{meaning, sentence}, "\n\n"))
		return model.Candidate{SourceID: c.Spec.Path, ItemID: itemID, Title: word, Body: body, Weight: 1 + c.Spec.WeightBias, Metadata: map[string]string{"word": word, "meaning": meaning, "sentence": sentence}}
	case "anki_csv", "anki":
		front := field(record, 0)
		back := field(record, 1)
		tags := []string{}
		if len(record) > 2 && record[2] != "" {
			tags = strings.FieldsFunc(record[2], func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
		}
		return model.Candidate{SourceID: c.Spec.Path, ItemID: itemID, Title: front, Body: back, Weight: 1 + c.Spec.WeightBias, Tags: tags}
	default:
		return model.Candidate{SourceID: c.Spec.Path, ItemID: itemID, Title: field(record, 1), Body: strings.Join(record[1:], "\n"), Weight: 1 + c.Spec.WeightBias}
	}
}

func field(record []string, idx int) string {
	if idx < 0 || idx >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[idx])
}

func loadSkipWords(paths ...string) map[string]struct{} {
	set := map[string]struct{}{}
	for _, path := range paths {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			word := normalizeWord(line)
			if word == "" {
				continue
			}
			set[word] = struct{}{}
		}
	}
	return set
}

func shouldSkipCorpusCandidate(candidate model.Candidate, skipWords map[string]struct{}, kind string) bool {
	if len(skipWords) == 0 {
		return false
	}
	if _, ok := skipWords[normalizeWord(candidate.ItemID)]; ok {
		return true
	}
	if _, ok := skipWords[normalizeWord(candidate.Title)]; ok {
		return true
	}
	if strings.Contains(strings.ToLower(kind), "vocab") {
		if word, ok := candidate.Metadata["word"]; ok {
			if _, skip := skipWords[normalizeWord(word)]; skip {
				return true
			}
		}
	}
	return false
}

func normalizeWord(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.Trim(text, ",.;:!?\"'()[]{}")
	return text
}
