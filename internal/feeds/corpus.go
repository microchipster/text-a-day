// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"textaday/internal/model"

	_ "modernc.org/sqlite"
)

type CorpusSource struct {
	Spec model.SourceSpec
}

type wordEnrichment struct {
	Definition      string   `json:"definition"`
	Frequency       int64    `json:"frequency,omitempty"`
	PartOfSpeech    string   `json:"part_of_speech"`
	DefinitionTypes []string `json:"-"`
	Pronunciation   string   `json:"pronunciation"`
	Etymology       string   `json:"etymology"`
	Synonyms        []string `json:"synonyms"`
	Antonyms        []string `json:"antonyms"`
	Examples        []string `json:"examples"`
	Translations    []string `json:"translations"`
}

func (c *CorpusSource) Describe() string { return c.Spec.Kind }

func (c *CorpusSource) Candidates(ctx context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	path := c.Spec.Path
	if path == "" {
		return nil, state, fmt.Errorf("%s source missing path", c.Spec.Kind)
	}
	raw, err := readSourceBytes(ctx, path)
	if err != nil {
		return nil, state, fmt.Errorf("read %s source %q: %w", c.Spec.Kind, path, err)
	}
	reader := csv.NewReader(strings.NewReader(string(raw)))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, state, fmt.Errorf("parse %s source %q: %w", c.Spec.Kind, path, err)
	}
	skipWords, err := loadSkipWords(ctx, c.Spec.KnownWordsPath, c.Spec.ExcludedPath)
	if err != nil {
		return nil, state, fmt.Errorf("load skip-word files: %w", err)
	}

	if isVocabKind(c.Spec.Kind) {
		return c.vocabularyCandidates(ctx, records, skipWords)
	}

	items := make([]model.Candidate, 0, len(records))
	for i, record := range records {
		if len(record) == 0 {
			continue
		}
		candidate := c.recordToCandidate(i, record)
		if candidate.ItemID == "" {
			continue
		}
		if NormalizeKind(c.Spec.Kind) == "quote_csv" || NormalizeKind(c.Spec.Kind) == "quote" {
			if !ValidQuoteCandidate(candidate) {
				continue
			}
		}
		if shouldSkipCorpusCandidate(candidate, skipWords, c.Spec.Kind) {
			continue
		}
		items = append(items, candidate)
		if c.Spec.Limit > 0 && len(items) >= c.Spec.Limit {
			break
		}
	}
	return items, state, nil
}

func (c *CorpusSource) vocabularyCandidates(ctx context.Context, records [][]string, skipWords map[string]struct{}) ([]model.Candidate, model.StreamState, error) {
	if len(records) == 0 {
		return nil, model.StreamState{}, fmt.Errorf("vocab source %q is empty", c.Spec.Path)
	}
	header := csvHeader(records[0])
	if _, ok := header["word"]; !ok {
		return nil, model.StreamState{}, fmt.Errorf("vocab source %q must have a header row containing word", c.Spec.Path)
	}
	dictionary, err := loadWordEnrichment(ctx, c.Spec.DictionaryPath)
	if err != nil {
		return nil, model.StreamState{}, fmt.Errorf("load word dictionary: %w", err)
	}
	rhymes, err := loadWordRhymes(ctx, c.Spec.RhymePath)
	if err != nil {
		return nil, model.StreamState{}, fmt.Errorf("load word rhymes: %w", err)
	}
	histogram, err := loadWordHistogram(ctx, c.Spec.HistogramPath)
	if err != nil {
		return nil, model.StreamState{}, fmt.Errorf("load word histogram: %w", err)
	}
	items := make([]model.Candidate, 0, len(records)-1)
	for i, record := range records[1:] {
		if len(record) == 0 {
			continue
		}
		candidate := c.vocabRecordToCandidate(i, record, header)
		if candidate.ItemID == "" {
			continue
		}
		if shouldSkipCorpusCandidate(candidate, skipWords, c.Spec.Kind) {
			continue
		}
		if band := candidate.Metadata["freq_band"]; band == "9" || band == "10" {
			continue
		}
		applyWordEnrichment(&candidate, dictionary, rhymes)
		if c.Spec.HistogramPath != "" {
			candidate.Frequency = dictionary[normalizeWord(candidate.Title)].Frequency
			candidate.Weight = vocabularyWeight(candidate, histogram, c.Spec.WeightBias)
		} else {
			candidate.Weight = vocabularyScoreWeight(candidate)
		}
		items = append(items, candidate)
	}
	sortVocabularyCandidates(items)
	if c.Spec.Limit > 0 && len(items) > c.Spec.Limit {
		items = items[:c.Spec.Limit]
	}
	return items, model.StreamState{}, nil
}

func csvHeader(record []string) map[string]int {
	header := make(map[string]int, len(record))
	for i, value := range record {
		header[strings.ToLower(strings.TrimSpace(value))] = i
	}
	return header
}

func recordField(record []string, header map[string]int, name string) string {
	index, ok := header[name]
	if !ok || index < 0 || index >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[index])
}

func (c *CorpusSource) vocabRecordToCandidate(index int, record []string, header map[string]int) model.Candidate {
	word := recordField(record, header, "word")
	if word == "" {
		return model.Candidate{}
	}
	definition := recordField(record, header, "definition")
	example := recordField(record, header, "example")
	metadata := map[string]string{
		"word":             word,
		"meaning":          definition,
		"definition":       definition,
		"part_of_speech":   recordField(record, header, "pos"),
		"definition_types": recordField(record, header, "pos"),
		"sentence":         example,
		"example_source":   recordField(record, header, "example_source"),
		"synonyms":         recordField(record, header, "synonyms"),
		"antonyms":         recordField(record, header, "antonyms"),
		"register":         recordField(record, header, "register"),
		"difficulty":       recordField(record, header, "difficulty"),
		"tier":             recordField(record, header, "tier"),
		"literary_score":   recordField(record, header, "literary_score"),
		"freq_band":        recordField(record, header, "freq_band"),
		"semantic_field":   recordField(record, header, "semantic_field"),
	}
	for key, value := range metadata {
		if strings.TrimSpace(value) == "" {
			delete(metadata, key)
		}
	}
	bodyParts := nonEmpty([]string{definition, example})
	return model.Candidate{
		SourceID: c.Spec.Path,
		ItemID:   word,
		Title:    word,
		Body:     strings.Join(bodyParts, "\n\n"),
		Weight:   1,
		Metadata: metadata,
	}
}

func vocabularyScoreWeight(candidate model.Candidate) float64 {
	score, err := strconv.Atoi(strings.TrimSpace(candidate.Metadata["literary_score"]))
	if err != nil || score <= 0 {
		return 1
	}
	return 1 + float64(score)/100
}

func sortVocabularyCandidates(items []model.Candidate) {
	tierRank := map[string]int{"core": 0, "extended": 1, "deep": 2}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		leftTier, leftOK := tierRank[left.Metadata["tier"]]
		if !leftOK {
			leftTier = 99
		}
		rightTier, rightOK := tierRank[right.Metadata["tier"]]
		if !rightOK {
			rightTier = 99
		}
		if leftTier != rightTier {
			return leftTier < rightTier
		}
		leftDifficulty, _ := strconv.Atoi(left.Metadata["difficulty"])
		rightDifficulty, _ := strconv.Atoi(right.Metadata["difficulty"])
		if leftDifficulty != rightDifficulty {
			return leftDifficulty < rightDifficulty
		}
		leftScore, _ := strconv.Atoi(left.Metadata["literary_score"])
		rightScore, _ := strconv.Atoi(right.Metadata["literary_score"])
		if leftScore != rightScore {
			return leftScore > rightScore
		}
		return left.Title < right.Title
	})
}

func cleanWordList(values []string) []string {
	kept := make([]string, 0, len(values))
	for _, value := range values {
		v := strings.TrimSpace(value)
		if v != "" && !isNumericOrInvalidWord(v) {
			kept = append(kept, v)
		}
	}
	return kept
}

func applyWordEnrichment(candidate *model.Candidate, dictionary map[string]wordEnrichment, rhymes map[string][]string) {
	word := normalizeWord(candidate.Title)
	hadDefinition := strings.TrimSpace(candidate.Metadata["definition"]) != ""
	hadSentence := strings.TrimSpace(candidate.Metadata["sentence"]) != ""
	entry, ok := dictionary[word]
	if ok {
		if entry.Definition != "" && !hadDefinition {
			candidate.Metadata["definition"] = entry.Definition
		}
		if len(entry.DefinitionTypes) > 0 && strings.TrimSpace(candidate.Metadata["definition_types"]) == "" {
			candidate.Metadata["definition_types"] = strings.Join(entry.DefinitionTypes, "; ")
		}
		if entry.Etymology != "" && strings.TrimSpace(candidate.Metadata["etymology"]) == "" {
			candidate.Metadata["etymology"] = entry.Etymology
		}
		if len(entry.Synonyms) > 0 && strings.TrimSpace(candidate.Metadata["synonyms"]) == "" {
			synonyms := cleanWordList(entry.Synonyms)
			if len(synonyms) > 0 {
				candidate.Metadata["synonyms"] = strings.Join(synonyms, ", ")
			}
		}
		if len(entry.Antonyms) > 0 && strings.TrimSpace(candidate.Metadata["antonyms"]) == "" {
			antonyms := cleanWordList(entry.Antonyms)
			if len(antonyms) > 0 {
				candidate.Metadata["antonyms"] = strings.Join(antonyms, ", ")
			}
		}
		if len(entry.Translations) > 0 && strings.TrimSpace(candidate.Metadata["translations"]) == "" {
			candidate.Metadata["translations"] = strings.Join(entry.Translations, ", ")
		}
		if len(entry.Examples) > 0 && strings.TrimSpace(candidate.Metadata["sentence"]) == "" {
			candidate.Metadata["examples"] = strings.Join(entry.Examples, "\n")
		}
		if entry.Pronunciation != "" && strings.TrimSpace(candidate.Metadata["pronunciation"]) == "" {
			candidate.Metadata["pronunciation"] = entry.Pronunciation
		}
		parts := []string{candidate.Body}
		if entry.Definition != "" && !hadDefinition && !strings.Contains(candidate.Body, entry.Definition) {
			parts = append(parts, entry.Definition)
		}
		if len(entry.Examples) > 0 && !hadSentence {
			parts = append(parts, "Example: "+entry.Examples[0])
		}
		candidate.Body = strings.TrimSpace(strings.Join(nonEmpty(parts), "\n\n"))
	}
	if values := rhymes[word]; len(values) > 0 && strings.TrimSpace(candidate.Metadata["rhymes"]) == "" {
		candidate.Metadata["rhymes"] = strings.Join(values, ", ")
	}
}

func nonEmpty(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			result = append(result, value)
		}
	}
	return result
}

func loadWordEnrichment(ctx context.Context, path string) (map[string]wordEnrichment, error) {
	result := map[string]wordEnrichment{}
	if path == "" {
		return result, nil
	}
	resolved, err := resolveSourcePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	if strings.HasSuffix(strings.ToLower(resolved), ".db") || strings.HasSuffix(strings.ToLower(resolved), ".sqlite") {
		return loadSQLiteWordEnrichment(resolved)
	}
	raw, err := readSourceBytes(ctx, resolved)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	normalized := map[string]wordEnrichment{}
	for word, entry := range result {
		key := normalizeWord(word)
		if isMultiWordPhrase(key) {
			continue
		}
		if isProperNounOrBiographicalDefinition(entry.Definition) {
			continue
		}
		if entry.PartOfSpeech != "" {
			entry.DefinitionTypes = []string{entry.PartOfSpeech}
		}
		normalized[key] = entry
	}
	return normalized, nil
}

func loadSQLiteWordEnrichment(path string) (map[string]wordEnrichment, error) {
	result := map[string]wordEnrichment{}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer db.Close()

	var stemsExists int
	_ = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='stems'`).Scan(&stemsExists)

	var query string
	if stemsExists > 0 {
		query = `SELECT d.word, d.part_of_speech, d.definition, COALESCE(s.google_ngram_frequency, 0) FROM dictionary d LEFT JOIN stems s ON s.word = d.word WHERE d.word <> ''`
	} else {
		query = `SELECT word, part_of_speech, definition, 0 FROM dictionary WHERE word <> ''`
	}

	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("read dictionary table in %q: %w", path, err)
	}
	defer rows.Close()
	for rows.Next() {
		var word, partOfSpeech, definition sql.NullString
		var frequency int64
		if err := rows.Scan(&word, &partOfSpeech, &definition, &frequency); err != nil {
			return nil, fmt.Errorf("scan dictionary table in %q: %w", path, err)
		}
		defStr := strings.TrimSpace(definition.String)
		if defStr == "" || isProperNounOrBiographicalDefinition(defStr) {
			continue
		}
		key := normalizeWord(word.String)
		if isMultiWordPhrase(key) {
			continue
		}
		entry := result[key]
		entry.Definition = strings.TrimSpace(strings.Join(nonEmpty([]string{entry.Definition, defStr}), "; "))
		if frequency > entry.Frequency {
			entry.Frequency = frequency
		}
		if defStr != "" && partOfSpeech.String != "" {
			entry.DefinitionTypes = append(entry.DefinitionTypes, partOfSpeech.String)
		}
		result[key] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dictionary table in %q: %w", path, err)
	}
	pronunciations, err := db.Query(`SELECT word, stress_syllables FROM word_variants WHERE stress_syllables IS NOT NULL AND stress_syllables <> '' ORDER BY rowid`)
	if err == nil {
		defer pronunciations.Close()
		for pronunciations.Next() {
			var word, pronunciation sql.NullString
			if err := pronunciations.Scan(&word, &pronunciation); err != nil {
				return nil, fmt.Errorf("scan word pronunciations in %q: %w", path, err)
			}
			key := normalizeWord(word.String)
			entry := result[key]
			if entry.Pronunciation == "" {
				entry.Pronunciation = strings.TrimSpace(pronunciation.String)
				result[key] = entry
			}
		}
		if err := pronunciations.Err(); err != nil {
			return nil, fmt.Errorf("iterate word pronunciations in %q: %w", path, err)
		}
	}
	thesaurus, err := db.Query(`SELECT word, synonyms, antonyms FROM thesaurus WHERE word <> ''`)
	if err == nil {
		defer thesaurus.Close()
		for thesaurus.Next() {
			var word, synonyms, antonyms string
			if err := thesaurus.Scan(&word, &synonyms, &antonyms); err != nil {
				return nil, fmt.Errorf("scan thesaurus table in %q: %w", path, err)
			}
			key := normalizeWord(word)
			entry := result[key]
			entry.Synonyms = appendUnique(entry.Synonyms, splitList(synonyms)...)
			entry.Antonyms = appendUnique(entry.Antonyms, splitList(antonyms)...)
			result[key] = entry
		}
		if err := thesaurus.Err(); err != nil {
			return nil, fmt.Errorf("iterate thesaurus table in %q: %w", path, err)
		}
	}
	return result, nil
}

func splitList(value string) []string {
	return nonEmpty(strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == '|' }))
}

func appendUnique(values []string, additions ...string) []string {
	seen := make(map[string]struct{}, len(values)+len(additions))
	for _, value := range values {
		seen[normalizeWord(value)] = struct{}{}
	}
	for _, value := range additions {
		value = strings.TrimSpace(value)
		key := normalizeWord(value)
		if key != "" {
			if _, ok := seen[key]; !ok {
				values = append(values, value)
				seen[key] = struct{}{}
			}
		}
	}
	return values
}

func loadWordRhymes(ctx context.Context, path string) (map[string][]string, error) {
	result := map[string][]string{}
	if path == "" {
		return result, nil
	}
	resolved, err := resolveSourcePath(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}
	if strings.HasSuffix(strings.ToLower(resolved), ".db") || strings.HasSuffix(strings.ToLower(resolved), ".sqlite") {
		return loadSQLiteWordRhymes(resolved)
	}
	raw, err := readSourceBytes(ctx, resolved)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	normalized := map[string][]string{}
	for word, values := range result {
		normalized[normalizeWord(word)] = values
	}
	return normalized, nil
}

func loadSQLiteWordRhymes(path string) (map[string][]string, error) {
	result := map[string][]string{}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer db.Close()
	groups := [4]map[string][]string{
		{},
		{},
		{},
		{},
	}
	rows, err := db.Query(`
		SELECT word, stress_syllables, last_syllable, last_two_syllables, last_three_syllables
		FROM word_variants
		WHERE has_definition = 1
		  AND (last_syllable <> '' OR last_two_syllables <> '' OR last_three_syllables <> '')`)
	if err != nil {
		return nil, fmt.Errorf("read rhyme variants in %q: %w", path, err)
	}
	defer rows.Close()
	for rows.Next() {
		var word, stress, last, lastTwo, lastThree sql.NullString
		if err := rows.Scan(&word, &stress, &last, &lastTwo, &lastThree); err != nil {
			return nil, fmt.Errorf("scan rhyme variants in %q: %w", path, err)
		}
		addRhymeVariant(groups[:], word.String, stress.String, last.String, lastTwo.String, lastThree.String)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rhyme variants in %q: %w", path, err)
	}
	for _, group := range groups {
		groupKeys := make([]string, 0, len(group))
		for key := range group {
			groupKeys = append(groupKeys, key)
		}
		sort.Strings(groupKeys)
		for _, key := range groupKeys {
			words := append([]string(nil), group[key]...)
			sort.Strings(words)
			for _, word := range words {
				for _, other := range words {
					if other != word && len(result[word]) < 20 {
						result[word] = appendUnique(result[word], other)
					}
				}
			}
		}
	}
	return result, nil
}

func addRhymeVariant(groups []map[string][]string, word, stress, last, lastTwo, lastThree string) {
	addRhymeGroupWords(groups[0], word, stress)
	addRhymeGroupWords(groups[1], word, last)
	addRhymeGroupWords(groups[2], word, lastTwo)
	addRhymeGroupWords(groups[3], word, lastThree)
}

func addRhymeGroupWords(group map[string][]string, word string, signatures ...string) {
	word = normalizeWord(word)
	if word == "" {
		return
	}
	for _, signature := range signatures {
		signature = strings.TrimSpace(signature)
		if signature != "" {
			group[signature] = appendUnique(group[signature], word)
		}
	}
}

func vocabularyWeight(candidate model.Candidate, histogram map[string]float64, bias float64) float64 {
	weight := 1 + bias*wordUtilityWeight(candidate)
	if candidate.Frequency > 0 {
		weight *= wordFrequencyPreference(candidate.Frequency)
	} else if count := histogramCount(candidate.Title, histogram); count > 0 {
		weight /= 1 + math.Log1p(count)*(1+bias)
	}
	return weight
}

func wordFrequencyPreference(frequency int64) float64 {
	if frequency <= 0 {
		return 1
	}
	// Prefer the middle of the useful band. Too common and too obscure both lose.
	distance := math.Abs(math.Log10(float64(frequency)) - math.Log10(5000))
	return 0.25 + 0.75*math.Exp(-distance*distance/0.5)
}

func histogramCount(title string, histogram map[string]float64) float64 {
	normalized := normalizeWord(title)
	if normalized == "" {
		return 0
	}
	if count := histogram[normalized]; count > 0 {
		return count
	}
	if !strings.Contains(normalized, " ") && !strings.Contains(normalized, "\t") {
		return 0
	}
	total := 0.0
	for _, word := range strings.FieldsFunc(normalized, func(r rune) bool {
		return !unicode.IsLetter(r)
	}) {
		if len(word) < 2 {
			continue
		}
		if count := histogram[word]; count > 0 {
			total += count
		}
	}
	return total
}

func wordUtilityWeight(candidate model.Candidate) float64 {
	keys := []string{"definition", "etymology", "synonyms", "antonyms", "examples", "translations", "rhymes"}
	score := 0.0
	for _, key := range keys {
		if strings.TrimSpace(candidate.Metadata[key]) != "" {
			score += 1
		}
	}
	if strings.TrimSpace(candidate.Metadata["meaning"]) != "" {
		score += 0.25
	}
	if strings.TrimSpace(candidate.Metadata["sentence"]) != "" {
		score += 0.25
	}
	if len(strings.TrimSpace(candidate.Title)) >= 6 {
		score += 0.25
	}
	return score / 4
}

func loadWordHistogram(ctx context.Context, path string) (map[string]float64, error) {
	result := map[string]float64{}
	if path == "" {
		return result, nil
	}
	raw, err := readSourceBytes(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		var object map[string]float64
		if json.Unmarshal(raw, &object) == nil {
			for word, count := range object {
				result[normalizeWord(word)] = count
			}
			return result, nil
		}
		var records []struct {
			Word  string  `json:"word"`
			Count float64 `json:"count"`
		}
		if err := json.Unmarshal(raw, &records); err != nil {
			return nil, fmt.Errorf("parse %q as histogram: %w", path, err)
		}
		for _, record := range records {
			result[normalizeWord(record.Word)] = record.Count
		}
		return result, nil
	}
	reader := csv.NewReader(strings.NewReader(string(raw)))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse %q as histogram: %w", path, err)
	}
	for index, record := range records {
		if len(record) < 2 {
			return nil, fmt.Errorf("parse %q as histogram: row %d has fewer than two fields", path, index+1)
		}
		if index == 0 && strings.EqualFold(strings.TrimSpace(record[0]), "word") {
			continue
		}
		count, err := strconv.ParseFloat(strings.TrimSpace(record[1]), 64)
		if err != nil {
			return nil, fmt.Errorf("parse %q as histogram: row %d count: %w", path, index+1, err)
		}
		result[normalizeWord(record[0])] = count
	}
	return result, nil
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
		return model.Candidate{SourceID: c.Spec.Path, ItemID: itemID, Title: author, Body: formatQuoteBody(quote, author), Weight: 1 + c.Spec.WeightBias, Metadata: map[string]string{"author": author, "quote": quote}}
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

func loadSkipWords(ctx context.Context, paths ...string) (map[string]struct{}, error) {
	set := map[string]struct{}{}
	for _, path := range paths {
		if path == "" {
			continue
		}
		data, err := readSourceBytes(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", path, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			word := normalizeWord(line)
			if word == "" {
				continue
			}
			set[word] = struct{}{}
		}
	}
	return set, nil
}

var (
	dateBiographicalRegex = regexp.MustCompile(`(?i)\(\s*(?:born\s+in\s+)?(?:\d{3,4}\s*-\s*\d{3,4}|\d{3,4}\s*-|born\s+in\s+\d{3,4}|\d{1,2}(?:st|nd|rd|th)\s+century|fl\.\s+\d{3,4})\s*\)`)

	geoDefinitionRegex = regexp.MustCompile(`(?i)^(?:(?:a|the|an)\s+)?(?:capital|largest city|city|port|town|province|state|river|mountain|island|country|republic|lake|county|ancient city|village|administrative district|borough|department|kingdom|principality|seaport|peninsula|strait|volcano|sheikhdom|sultanate|emirate|archipelago|atoll|oasis|plateau|gulf|bay|sea|ocean|canal)\s+(?:in|of|on|near)\b|^capital\s+of\s+`)

	bioDefinitionRegex = regexp.MustCompile(`(?i)^(?:(?:United States|American|English|British|French|German|Italian|Spanish|Russian|Greek|Roman|Irish|Scottish|Welsh|Austrian|Polish|Swedish|Norwegian|Danish|Finnish|Dutch|Belgian|Swiss|Canadian|Australian|Chinese|Japanese|Indian|Jewish|Egyptian|Persian|Arab|Hungarian|Czech|Mexican|Brazilian)\s+(?:sociologist|painter|poet|general|physicist|chemist|biologist|author|writer|novelist|mathematician|philosopher|composer|conductor|inventor|educator|statesman|politician|jurist|astronomer|sculptor|dramatist|playwright|architect|naturalist|botanist|zoologist|economist|historian|psychologist|theologian|explorer|archaeologist|physician|surgeon|prizefighter|athlete|swimmer|runner|tennis player|actor|actress|comedian|comedienne|singer|filmmaker|clergyman|abbot|bishop|pope|king|queen|emperor|empress|prince|princess|duke|duchess|monarch|ruler|czar|tsar|president|prime minister)|(?:\d+(?:st|nd|rd|th)\s+)?(?:President|Prime Minister|King|Queen|Emperor|Pope|Baron|Earl|Viscount|Duke|Count|Lord)\s+(?:of|who)|an indigenous person who was born|\((?:Greek|Roman|Norse|Egyptian|Hindu)\s+mythology\)\s+(?:the|a)\s+)`)
)

func isProperNounOrBiographicalDefinition(def string) bool {
	def = strings.TrimSpace(def)
	if def == "" {
		return false
	}
	if dateBiographicalRegex.MatchString(def) {
		return true
	}
	if geoDefinitionRegex.MatchString(def) {
		return true
	}
	if bioDefinitionRegex.MatchString(def) {
		return true
	}
	return false
}

func isMultiWordPhrase(text string) bool {
	text = strings.TrimSpace(text)
	return strings.Contains(text, " ") || strings.Contains(text, "_")
}

func shouldSkipCorpusCandidate(candidate model.Candidate, skipWords map[string]struct{}, kind string) bool {
	if isVocabKind(kind) {
		if strings.TrimSpace(candidate.Title) == "" || isNumericOrInvalidWord(candidate.Title) || isMultiWordPhrase(candidate.Title) {
			return true
		}
	}
	if len(skipWords) == 0 {
		return false
	}
	if _, ok := skipWords[normalizeWord(candidate.ItemID)]; ok {
		return true
	}
	if _, ok := skipWords[normalizeWord(candidate.Title)]; ok {
		return true
	}
	if isVocabKind(kind) {
		if word, ok := candidate.Metadata["word"]; ok {
			if _, skip := skipWords[normalizeWord(word)]; skip {
				return true
			}
		}
	}
	return false
}

func isVocabKind(kind string) bool {
	k := strings.ToLower(NormalizeKind(kind))
	return k == "vocab_csv" || k == "vocab" || k == "dictionary" || strings.Contains(k, "vocab")
}

var romanNumeralTokens = map[string]struct{}{
	"i": {}, "ii": {}, "iii": {}, "iv": {}, "v": {}, "vi": {}, "vii": {}, "viii": {}, "ix": {}, "x": {},
	"xi": {}, "xii": {}, "xiii": {}, "xiv": {}, "xv": {}, "xvi": {}, "xvii": {}, "xviii": {}, "xix": {}, "xx": {},
}

const minimumWordLetters = 3

var numeralTokens = map[string]struct{}{
	"zero": {}, "one": {}, "two": {}, "three": {}, "four": {}, "five": {}, "six": {}, "seven": {},
	"eight": {}, "nine": {}, "ten": {}, "eleven": {}, "twelve": {}, "thirteen": {}, "fourteen": {},
	"fifteen": {}, "sixteen": {}, "seventeen": {}, "eighteen": {}, "nineteen": {},
	"twenty": {}, "thirty": {}, "forty": {}, "fifty": {}, "sixty": {}, "seventy": {}, "eighty": {},
	"ninety": {}, "hundred": {}, "hundreds": {}, "thousand": {}, "thousands": {}, "million": {}, "millions": {},
	"billion": {}, "billions": {}, "trillion": {}, "trillions": {}, "quadrillion": {}, "quadrillions": {},
	"first": {}, "second": {}, "third": {}, "fourth": {}, "fifth": {}, "sixth": {}, "seventh": {},
	"eighth": {}, "ninth": {}, "tenth": {}, "eleventh": {}, "twelfth": {}, "thirteenth": {},
	"fourteenth": {}, "fifteenth": {}, "sixteenth": {}, "seventeenth": {}, "eighteenth": {}, "nineteenth": {},
	"twentieth": {}, "thirtieth": {}, "fortieth": {}, "fiftieth": {}, "sixtieth": {}, "seventieth": {},
	"eightieth": {}, "ninetieth": {}, "hundredth": {}, "thousandth": {}, "millionth": {}, "billionth": {},
	"and": {}, "a": {}, "an": {},
}

func isNumericOrInvalidWord(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return true
	}
	letterCount := 0
	for _, r := range text {
		if unicode.IsNumber(r) {
			return true
		}
		if unicode.IsLetter(r) {
			letterCount++
		}
	}
	if letterCount < minimumWordLetters {
		return true
	}
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	if len(words) > 0 {
		if _, isRoman := romanNumeralTokens[words[0]]; isRoman {
			if len(words) > 1 || (words[0] != "i" && words[0] != "v" && words[0] != "x") {
				return true
			}
		}
		if allNumberWords(words) {
			return true
		}
	}
	return false
}

func allNumberWords(words []string) bool {
	for _, token := range words {
		if _, ok := numeralTokens[token]; !ok {
			return false
		}
	}
	return true
}

// ValidWordToken reports whether a token is a plain real word suitable for user-facing lists like rhymes.
func ValidWordToken(text string) bool {
	return !isNumericOrInvalidWord(text)
}

func normalizeWord(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.Trim(text, ",.;:!?\"'()[]{}")
	return text
}
