// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"textaday/internal/feeds"
	"textaday/internal/model"
)

const (
	wordBoostMaxAttempts = 3
	wordBoostRetryDelay  = 250 * time.Millisecond
)

func (s *Service) isWordSource(spec model.StreamSpec) bool {
	switch normalizeKind(spec.Source.Kind) {
	case "vocab_csv", "vocab":
		return true
	default:
		return false
	}
}

func (s *Service) wordBoostEndpoints() (string, []aiEndpoint) {
	apiKey := strings.TrimSpace(s.config.TextADayAIAPIKey)
	models := s.config.WordModels()
	urls := s.config.WordURLs()
	return apiKey, resolveAIEndpoints(models, urls)
}

func (s *Service) boostWordCandidate(ctx context.Context, spec model.StreamSpec, candidate model.Candidate) (model.Candidate, bool, error) {
	var usedDictionaryExample bool
	if !wordSentenceLooksComplete(candidate.Metadata["sentence"]) {
		if examples := strings.TrimSpace(candidate.Metadata["examples"]); examples != "" {
			items := strings.Split(examples, "\n")
			for index, item := range items {
				first := strings.TrimSpace(item)
				if first == "" || !wordSentenceLooksComplete(first) {
					continue
				}
				boosted := candidate
				boosted.Metadata = cloneMetadata(candidate.Metadata)
				boosted.Metadata["sentence"] = first
				remaining := make([]string, 0, len(items)-1)
				for i, other := range items {
					if i == index {
						continue
					}
					if other = strings.TrimSpace(other); other != "" {
						remaining = append(remaining, other)
					}
				}
				if len(remaining) == 0 {
					delete(boosted.Metadata, "examples")
				} else {
					boosted.Metadata["examples"] = strings.Join(remaining, "\n")
				}
				s.logf("word sentence boost skipped word=%q using dictionary example", candidate.Title)
				candidate = boosted
				usedDictionaryExample = true
				break
			}
		}
	}
	if wordSentenceLooksComplete(candidate.Metadata["sentence"]) {
		return s.fillWordMetadata(ctx, spec, candidate, usedDictionaryExample)
	}
	apiKey, endpoints := s.wordBoostEndpoints()
	if apiKey == "" {
		return candidate, false, nil
	}
	if len(endpoints) == 0 {
		err := errors.New("word AI configuration is missing endpoints")
		s.logf("word sentence boost failed word=%q error=%v", candidate.Title, err)
		return candidate, false, err
	}
	prompt := wordBoostPrompt(spec, candidate, false)
	var lastErr error
	for _, ep := range endpoints {
		s.logf("word sentence boost requesting enhancement for %q model=%q endpoint=%q", candidate.Title, ep.Model, ep.APIURL)
		start := time.Now()
		result, err := s.requestWordSentence(ctx, apiKey, ep.APIURL, ep.Model, prompt, false)
		if err != nil {
			s.logf("word sentence boost failed word=%q model=%q endpoint=%q in %v error=%v", candidate.Title, ep.Model, ep.APIURL, time.Since(start), err)
			lastErr = fmt.Errorf("model %s on %s: %w", ep.Model, ep.APIURL, err)
			continue
		}
		if result.Sentence == "" {
			err := errors.New("empty word sentence boost")
			s.logf("word sentence boost failed word=%q model=%q endpoint=%q in %v error=%v", candidate.Title, ep.Model, ep.APIURL, time.Since(start), err)
			lastErr = fmt.Errorf("model %s on %s: %w", ep.Model, ep.APIURL, err)
			continue
		}
		boosted := applyWordSentenceBoost(candidate, result.Sentence)
		boosted.Metadata = cloneMetadata(boosted.Metadata)
		if strings.TrimSpace(boosted.Metadata["pronunciation"]) == "" {
			if pronunciation := normalizeBoostedPronunciation(result.Pronunciation); pronunciation != "" {
				boosted.Metadata["pronunciation"] = pronunciation
			}
		}
		if strings.TrimSpace(boosted.Metadata["rhymes"]) == "" {
			if rhymes := compactWordList(strings.Join(vetRhymeList(result.Rhymes), ", "), 8, 180); rhymes != "" {
				boosted.Metadata["rhymes"] = rhymes
			}
		}
		s.logf("word sentence boost completed for %q in %v (model=%s, pronunciation=%s, rhymes=%d)", candidate.Title, time.Since(start), ep.Model, boosted.Metadata["pronunciation"], len(vetRhymeList(result.Rhymes)))
		return boosted, true, nil
	}
	return candidate, false, lastErr
}

// fillWordMetadata fills missing pronunciation and rhymes for a candidate that
// already has an example sentence. Failure is not fatal: the sentence stands.
func (s *Service) fillWordMetadata(ctx context.Context, spec model.StreamSpec, candidate model.Candidate, changed bool) (model.Candidate, bool, error) {
	needPronunciation := strings.TrimSpace(candidate.Metadata["pronunciation"]) == ""
	needRhymes := strings.TrimSpace(candidate.Metadata["rhymes"]) == ""
	if !needPronunciation && !needRhymes {
		return candidate, changed, nil
	}
	apiKey, endpoints := s.wordBoostEndpoints()
	if apiKey == "" {
		s.logf("word metadata boost skipped word=%q no AI key", candidate.Title)
		return candidate, changed, nil
	}
	if len(endpoints) == 0 {
		s.logf("word metadata boost skipped word=%q no endpoints", candidate.Title)
		return candidate, changed, nil
	}
	prompt := wordBoostPrompt(spec, candidate, true)
	for _, ep := range endpoints {
		s.logf("word metadata boost requesting pronunciation/rhymes for %q model=%q endpoint=%q", candidate.Title, ep.Model, ep.APIURL)
		start := time.Now()
		result, err := s.requestWordSentence(ctx, apiKey, ep.APIURL, ep.Model, prompt, true)
		if err != nil {
			s.logf("word metadata boost failed word=%q model=%q endpoint=%q in %v error=%v", candidate.Title, ep.Model, ep.APIURL, time.Since(start), err)
			continue
		}
		boosted := candidate
		boosted.Metadata = cloneMetadata(candidate.Metadata)
		if needPronunciation {
			if pronunciation := normalizeBoostedPronunciation(result.Pronunciation); pronunciation != "" {
				boosted.Metadata["pronunciation"] = pronunciation
			}
		}
		if needRhymes {
			if rhymes := compactWordList(strings.Join(vetRhymeList(result.Rhymes), ", "), 8, 180); rhymes != "" {
				boosted.Metadata["rhymes"] = rhymes
			}
		}
		s.logf("word metadata boost completed for %q in %v (model=%s, pronunciation=%s, rhymes=%d)", candidate.Title, time.Since(start), ep.Model, boosted.Metadata["pronunciation"], len(vetRhymeList(result.Rhymes)))
		return boosted, true, nil
	}
	s.logf("word metadata boost gave up word=%q keeping sentence only", candidate.Title)
	return candidate, changed, nil
}

type wordBoostResult struct {
	Sentence      string   `json:"sentence"`
	Synonyms      []string `json:"synonyms"`
	Antonyms      []string `json:"antonyms"`
	Rhymes        []string `json:"rhymes"`
	Pronunciation string   `json:"pronunciation"`
}

func (s *Service) requestWordSentence(ctx context.Context, apiKey, baseURL, modelName, prompt string, metadataOnly bool) (wordBoostResult, error) {
	requestKind := "word-sentence"
	if metadataOnly {
		requestKind = "word-metadata"
	}
	key := requestCacheKey(requestKind, apiKey, baseURL, modelName, prompt)
	if cached, ok, backoff := s.cachedRequest(key, cacheNow()); ok {
		var result wordBoostResult
		if err := json.Unmarshal([]byte(cached), &result); err == nil {
			if (metadataOnly && (result.Pronunciation != "" || len(result.Rhymes) > 0)) || (!metadataOnly && strings.TrimSpace(result.Sentence) != "") {
				s.logf("word boost cache hit model=%q", modelName)
				return result, nil
			}
			s.logf("word boost cache invalid model=%q", modelName)
		} else if strings.TrimSpace(cached) != "" && !metadataOnly {
			sentence := normalizeWordSentence(cached)
			if sentence != "" {
				s.logf("word sentence boost legacy cache hit model=%q", modelName)
				return wordBoostResult{Sentence: sentence}, nil
			}
			s.logf("word sentence boost cache invalid model=%q error=empty response", modelName)
		}
	} else if backoff {
		s.logf("word sentence boost blocked by failure backoff model=%q", modelName)
		return wordBoostResult{}, errors.New("word sentence request is in failure backoff")
	}
	systemPrompt := "You improve vocabulary example sentences and missing word metadata. Return JSON only. The response always contains a \"sentence\" (one polished example sentence). If the prompt provides a pronunciation or rhymes, copy them into the JSON unchanged; if either is absent from the prompt, add it: \"pronunciation\" as standard IPA in slashes (e.g. \"/feɪn/\"), and \"rhymes\" as 4-8 real, plain, common rhyming words. Keep the sentence faithful, vivid, and natural. If unsure, lightly polish the existing sentence rather than changing the meaning."
	if metadataOnly {
		systemPrompt = "You fill missing vocabulary metadata only. Return JSON only with \"pronunciation\" as standard IPA in slashes (e.g. \"/feɪn/\") and \"rhymes\" as 4-8 real, plain, common rhyming words. Do not rewrite or include an example sentence."
	}
	requestBody := chatCompletionRequest{
		Model:       modelName,
		Temperature: 0.6,
		TopP:        1,
		MaxTokens:   1024,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: prompt},
		},
	}
	var lastErr error
	for attempt := 1; attempt <= wordBoostMaxAttempts; attempt++ {
		if attempt > 1 {
			timer := time.NewTimer(wordBoostRetryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return wordBoostResult{}, ctx.Err()
			case <-timer.C:
			}
		}
		s.logf("word sentence boost request model=%q endpoint=%q attempt=%d/%d", modelName, baseURL, attempt, wordBoostMaxAttempts)
		var response chatCompletionResponse
		if err := s.chatCompletion(ctx, apiKey, baseURL, requestBody, &response); err != nil {
			lastErr = err
			s.logf("word sentence boost request failed model=%q endpoint=%q attempt=%d/%d error=%v", modelName, baseURL, attempt, wordBoostMaxAttempts, err)
			continue
		}
		if len(response.Choices) == 0 {
			lastErr = errors.New("AI response did not include choices")
			s.logf("word sentence boost response empty model=%q endpoint=%q attempt=%d/%d choices=0", modelName, baseURL, attempt, wordBoostMaxAttempts)
			continue
		}
		content, contentErr := chatResponseContent(response.Choices[0].Message)
		if contentErr != nil {
			lastErr = contentErr
			s.logf("word sentence boost response invalid model=%q endpoint=%q attempt=%d/%d error=%v", modelName, baseURL, attempt, wordBoostMaxAttempts, contentErr)
			continue
		}
		if strings.TrimSpace(content) == "" {
			lastErr = errors.New("AI response was empty")
			s.logf("word sentence boost response empty content model=%q endpoint=%q attempt=%d/%d finish_reason=%q", modelName, baseURL, attempt, wordBoostMaxAttempts, response.Choices[0].FinishReason)
			continue
		}
		result, err := decodeWordBoost(content)
		if err != nil {
			lastErr = err
			s.logf("word sentence boost response invalid model=%q endpoint=%q attempt=%d/%d content_bytes=%d error=%v", modelName, baseURL, attempt, wordBoostMaxAttempts, len(content), err)
			continue
		}
		data, err := json.Marshal(result)
		if err != nil {
			return wordBoostResult{}, err
		}
		if err := s.cacheRequestSuccess(key, string(data)); err != nil {
			return wordBoostResult{}, err
		}
		return result, nil
	}
	if lastErr == nil {
		lastErr = errors.New("AI response was empty")
	}
	_ = s.cacheRequestFailure(key, cacheNow())
	finalErr := fmt.Errorf("word sentence boost failed after %d attempts: %w", wordBoostMaxAttempts, lastErr)
	s.logf("word sentence boost hard failure model=%q endpoint=%q attempts=%d error=%v", modelName, baseURL, wordBoostMaxAttempts, finalErr)
	return wordBoostResult{}, finalErr
}

func decodeWordBoost(raw string) (wordBoostResult, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return wordBoostResult{}, errors.New("AI response was empty")
	}
	jsonText := raw
	if start, end := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}'); start >= 0 && end > start {
		jsonText = raw[start : end+1]
	}
	var result wordBoostResult
	if err := json.Unmarshal([]byte(jsonText), &result); err == nil {
		polishWordBoostResult(&result)
		if result.Sentence != "" || result.Pronunciation != "" || len(result.Rhymes) > 0 {
			return result, nil
		}
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(jsonText), &payload); err == nil {
		result := wordBoostResult{
			Synonyms: wordListValue(payload["synonyms"]),
			Antonyms: wordListValue(payload["antonyms"]),
			Rhymes:   wordListValue(payload["rhymes"]),
		}
		if pronunciation, present := payload["pronunciation"]; present {
			result.Pronunciation = strings.TrimSpace(fmt.Sprint(pronunciation))
		}
		for _, key := range []string{"sentence", "example", "text", "content", "output"} {
			if value, ok := payload[key]; ok {
				if sentence := strings.TrimSpace(fmt.Sprint(value)); sentence != "" {
					result.Sentence = normalizeWordSentence(sentence)
					polishWordBoostResult(&result)
					return result, nil
				}
			}
		}
		if result.Pronunciation != "" || len(result.Rhymes) > 0 {
			polishWordBoostResult(&result)
			return result, nil
		}
		return wordBoostResult{}, errors.New("AI response JSON did not include a non-empty sentence")
	}
	if sentence := recoverTruncatedSentence(raw); sentence != "" {
		return wordBoostResult{Sentence: normalizeWordSentence(sentence)}, nil
	}
	if idx := strings.IndexByte(raw, '\n'); idx >= 0 {
		raw = raw[:idx]
	}
	raw = strings.TrimSpace(strings.Trim(raw, "`\"“”'"))
	raw = strings.TrimPrefix(raw, "Sentence:")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return wordBoostResult{}, errors.New("AI response was empty")
	}
	if !plausibleWordSentence(raw) {
		return wordBoostResult{}, fmt.Errorf("AI response was not a plausible sentence (%d bytes)", len(raw))
	}
	return wordBoostResult{Sentence: normalizeWordSentence(raw)}, nil
}

func polishWordBoostResult(result *wordBoostResult) {
	result.Sentence = normalizeWordSentence(result.Sentence)
	result.Pronunciation = normalizeBoostedPronunciation(result.Pronunciation)
	result.Rhymes = vetRhymeList(result.Rhymes)
}

func normalizeBoostedPronunciation(raw string) string {
	raw = strings.TrimSpace(strings.Trim(raw, "\"'`“”"))
	if raw == "" || len(raw) > 80 {
		return ""
	}
	inner := strings.TrimSpace(strings.Trim(raw, "/[]"))
	if !plausiblePhonetic(inner) {
		return ""
	}
	return "/" + inner + "/"
}

func plausiblePhonetic(inner string) bool {
	inner = strings.TrimSpace(inner)
	if inner == "" || len(inner) > 60 {
		return false
	}
	if strings.Count(inner, " ") > 2 {
		return false
	}
	var hasLetter bool
	for _, r := range inner {
		if unicode.IsNumber(r) || unicode.IsDigit(r) {
			return false
		}
		switch r {
		case '!', '?', ';', ':', ',', '"', '\'', '`', '<', '>', '=', '+', '*', '&', '%', '$', '#', '@', '(', ')', '{', '}':
			return false
		}
		if unicode.IsLetter(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

func vetRhymeList(values []string) []string {
	kept := make([]string, 0, minInt(8, len(values)))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || !feeds.ValidWordToken(value) {
			continue
		}
		lower := strings.ToLower(value)
		if _, ok := seen[lower]; ok {
			continue
		}
		seen[lower] = struct{}{}
		if len(kept) >= 8 {
			break
		}
		kept = append(kept, lower)
	}
	return kept
}

func plausibleWordSentence(raw string) bool {
	if raw == "" || len(raw) > 320 {
		return false
	}
	last := raw[len(raw)-1]
	if last == '.' || last == '!' || last == '?' || last == '"' {
		return true
	}
	var lastRune rune
	for _, r := range raw {
		lastRune = r
	}
	return lastRune == '”' || lastRune == '’'
}

func wordListValue(value any) []string {
	switch values := value.(type) {
	case []any:
		result := make([]string, 0, len(values))
		for _, value := range values {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" {
				result = append(result, text)
			}
		}
		return result
	case string:
		return strings.FieldsFunc(values, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '|' })
	default:
		return nil
	}
}

func recoverTruncatedSentence(raw string) string {
	marker := strings.Index(raw, `"sentence"`)
	if marker < 0 {
		return ""
	}
	remainder := raw[marker+len(`"sentence"`):]
	colon := strings.IndexByte(remainder, ':')
	if colon < 0 {
		return ""
	}
	value := strings.TrimSpace(remainder[colon+1:])
	value = strings.TrimPrefix(value, `"`)
	value = strings.TrimRight(value, `"}`)
	return strings.TrimSpace(value)
}

func wordSentenceLooksComplete(sentence string) bool {
	sentence = strings.TrimSpace(sentence)
	if sentence == "" {
		return false
	}
	sentence = strings.TrimRight(sentence, " \t\n\r\"'”’)]}")
	if sentence == "" {
		return false
	}
	if strings.HasSuffix(sentence, "…") {
		return true
	}
	switch sentence[len(sentence)-1] {
	case '.', '!', '?':
		return true
	default:
		return false
	}
}

func normalizeWordSentence(sentence string) string {
	sentence = strings.TrimSpace(sentence)
	sentence = strings.Trim(sentence, "`\"“”'")
	if sentence == "" {
		return ""
	}
	if last := sentence[len(sentence)-1]; last != '.' && last != '!' && last != '?' {
		sentence += "."
	}
	return sentence
}

func applyWordSentenceBoost(candidate model.Candidate, sentence string) model.Candidate {
	boosted := candidate
	boosted.Metadata = cloneMetadata(candidate.Metadata)
	originalSentence := strings.TrimSpace(boosted.Metadata["sentence"])
	boosted.Metadata["sentence"] = sentence
	if originalSentence != "" && originalSentence != sentence {
		boosted.Metadata["sentence_original"] = originalSentence
	}
	parts := strings.Split(boosted.Body, "\n\n")
	meaning := strings.TrimSpace(boosted.Metadata["meaning"])
	if len(parts) >= 2 {
		parts[1] = sentence
		boosted.Body = strings.Join(parts, "\n\n")
		return boosted
	}
	bodyParts := make([]string, 0, 2)
	if meaning != "" {
		bodyParts = append(bodyParts, meaning)
	}
	bodyParts = append(bodyParts, sentence)
	boosted.Body = strings.Join(bodyParts, "\n\n")
	return boosted
}

func formatWordBody(candidate model.Candidate) string {
	metadata := candidate.Metadata
	rawDefinition := firstWordMetadata(metadata, "definition", "meaning")
	definition := formatDefinitions(rawDefinition, firstWordMetadata(metadata, "definition_types", "part_of_speech"))
	sentence := strings.TrimSpace(metadata["sentence"])
	if sentence == "" {
		parts := strings.Split(candidate.Body, "\n\n")
		if len(parts) > 1 {
			sentence = strings.TrimSpace(parts[len(parts)-1])
		}
	}

	sections := make([]string, 0, 8)
	if pronunciation := formatPronunciation(metadata["pronunciation"]); pronunciation != "" {
		sections = append(sections, wordSection("Pronunciation", pronunciation))
	}
	if definition != "" {
		sections = append(sections, wordSection("Definition", definition))
	}
	if meaning := strings.TrimSpace(metadata["meaning"]); meaning != "" && meaning != rawDefinition {
		sections = append(sections, wordSection("Meaning", meaning))
	}
	if etymology := strings.TrimSpace(metadata["etymology"]); etymology != "" {
		sections = append(sections, wordSection("Etymology", etymology))
	}
	sentenceComplete := wordSentenceLooksComplete(sentence)
	if sentence != "" && sentenceComplete {
		sections = append(sections, wordSection("Example sentence", sentence))
	}
	if source := strings.TrimSpace(metadata["example_source"]); source != "" && sentenceComplete {
		sections = append(sections, wordSection("Source", source))
	}
	if thesaurus := formatThesaurus(metadata); thesaurus != "" {
		sections = append(sections, wordSection("Thesaurus", thesaurus))
	}
	if examples := compactWordList(metadata["examples"], 2, 320); examples != "" && examples != sentence {
		sections = append(sections, wordSection("More examples", examples))
	}
	if rhymes := compactWordList(metadata["rhymes"], 8, 180); rhymes != "" {
		sections = append(sections, wordSection("Rhymes", rhymes))
	}
	if translations := compactWordList(metadata["translations"], 4, 240); translations != "" {
		sections = append(sections, wordSection("Translations", translations))
	}
	if len(sections) == 0 {
		return strings.TrimSpace(candidate.Body)
	}
	return strings.Join(sections, "\n\n")
}

func wordSection(label, value string) string {
	if label == "Thesaurus" {
		return strings.TrimSpace(value)
	}
	glyph := map[string]string{
		"Definition":       "📖",
		"Meaning":          "📖",
		"Pronunciation":    "🔊",
		"Etymology":        "🧬",
		"Example sentence": "💬",
		"Source":           "📚",
		"More examples":    "📝",
		"Rhymes":           "🎵",
		"Translations":     "🌐",
	}[label]
	if glyph == "" {
		glyph = "•"
	}
	return glyph + " " + strings.TrimSpace(value)
}

func formatDefinitions(raw, rawTypes string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	definitions := splitWordDefinitions(raw)
	types := splitWordDefinitions(rawTypes)
	if len(definitions) <= 1 {
		if len(definitions) == 0 {
			return ""
		}
		return formatDefinition(definitions[0], types, 0)
	}
	if commonType := commonDefinitionType(types, len(definitions)); commonType != "" {
		return commonType + ": " + strings.Join(definitions, "; ")
	}
	formatted := []string{"Definitions:"}
	for i, definition := range definitions {
		formatted = append(formatted, fmt.Sprintf("%d. %s", i+1, formatDefinition(definition, types, i)))
	}
	return strings.Join(formatted, "\n")
}

func splitWordDefinitions(raw string) []string {
	definitions := make([]string, 0, 2)
	for _, line := range strings.Split(raw, "\n") {
		for _, definition := range strings.Split(line, "; ") {
			if definition = strings.TrimSpace(definition); definition != "" {
				definitions = append(definitions, definition)
			}
		}
	}
	return definitions
}

func formatDefinition(definition string, types []string, index int) string {
	if index < len(types) {
		if partOfSpeech := normalizePartOfSpeech(types[index]); partOfSpeech != "" {
			return partOfSpeech + ": " + definition
		}
	}
	return definition
}

func normalizePartOfSpeech(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "n", "noun":
		return "noun"
	case "v", "verb":
		return "verb"
	case "a", "s", "adj", "adjective":
		return "adjective"
	case "r", "adv", "adverb":
		return "adverb"
	default:
		return ""
	}
}

func commonDefinitionType(types []string, definitionCount int) string {
	if len(types) != definitionCount || len(types) == 0 {
		return ""
	}
	common := normalizePartOfSpeech(types[0])
	if common == "" {
		return ""
	}
	for _, value := range types[1:] {
		if normalizePartOfSpeech(value) != common {
			return ""
		}
	}
	return common
}

// ipaPhonemes maps CMUdict/ARPABET phonemes to IPA.
var ipaPhonemes = map[string]string{
	"AA": "ɑ", "AE": "æ", "AH": "ə", "AO": "ɔ", "AW": "aʊ", "AY": "aɪ",
	"B": "b", "CH": "tʃ", "D": "d", "DH": "ð", "E": "ə", "EH": "ɛ", "ER": "ər", "H": "h",
	"EY": "eɪ", "F": "f", "G": "ɡ", "HH": "h", "IH": "ɪ", "IY": "iː", "JH": "dʒ",
	"K": "k", "L": "l", "M": "m", "N": "n", "NG": "ŋ", "OW": "oʊ", "OY": "ɔɪ",
	"P": "p", "R": "r", "S": "s", "SH": "ʃ", "T": "t", "TH": "θ", "UH": "ʊ",
	"UW": "uː", "V": "v", "W": "w", "Y": "j", "Z": "z", "ZH": "ʒ",
}

// ipaPhonemeAt returns the longest known phoneme starting at index i.
//
// ARPABET arrives both space separated with stress digits ("IY1 L IY0") and
// concatenated without stress ("OWKIYAHLIHZAHM", the dictionary's
// stress_syllables), so matching is done by phoneme rather than by token.
// Two-character phonemes win because bare "H" is not a phoneme while "HH" is.
func ipaPhonemeAt(raw string, i int) (string, int) {
	if i+1 < len(raw) {
		if pair := raw[i : i+2]; ipaPhonemes[pair] != "" {
			// A pair ending in H followed by another H is a split, not a
			// digraph: "childhood" is D HH, not DH H. Only split when the
			// first letter is a phoneme of its own ("I" is not, "IH" stays).
			split := pair[1] == 'H' && i+2 < len(raw) && raw[i+2] == 'H' &&
				ipaPhonemes[pair[0:1]] != ""
			if !split {
				return pair, 2
			}
		}
	}
	if phoneme := raw[i : i+1]; ipaPhonemes[phoneme] != "" {
		return phoneme, 1
	}
	return "", 0
}

// formatPronunciation renders a stored pronunciation as IPA between slashes.
// Values that already are IPA (they contain a slash) pass through unchanged.
func formatPronunciation(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "/\\") {
		return raw
	}
	raw = strings.ToUpper(raw)
	var result strings.Builder
	for i := 0; i < len(raw); {
		switch raw[i] {
		case ' ', '\t', '-', '.', ',':
			i++
			continue
		}
		phoneme, width := ipaPhonemeAt(raw, i)
		if width == 0 {
			return ""
		}
		i += width
		if i < len(raw) {
			switch raw[i] {
			case '0':
				// CMUdict's explicit "no stress" marker carries no output.
				i++
			case '1':
				result.WriteRune('ˈ')
				i++
			case '2':
				result.WriteRune('ˌ')
				i++
			}
		}
		result.WriteString(ipaPhonemes[phoneme])
	}
	if result.Len() == 0 {
		return ""
	}
	return "/" + result.String() + "/"
}

// unicodeBold renders ASCII letters and digits in the bold math range.
func unicodeBold(value string) string {
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= 'A' && r <= 'Z':
			builder.WriteRune('𝗔' + (r - 'A'))
		case r >= 'a' && r <= 'z':
			builder.WriteRune('𝗮' + (r - 'a'))
		case r >= '0' && r <= '9':
			builder.WriteRune('𝟬' + (r - '0'))
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func firstWordMetadata(metadata map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(metadata[key]); value != "" {
			return value
		}
	}
	return ""
}

func formatThesaurus(metadata map[string]string) string {
	parts := make([]string, 0, 2)
	if synonyms := compactWordList(metadata["synonyms"], 8, 180); synonyms != "" {
		parts = append(parts, "➕ "+synonyms)
	}
	if antonyms := compactWordList(metadata["antonyms"], 6, 140); antonyms != "" {
		parts = append(parts, "➖ "+antonyms)
	}
	return strings.Join(parts, "\n")
}

func compactWordList(raw string, maxItems, maxChars int) string {
	if maxItems <= 0 || maxChars <= 0 {
		return ""
	}
	items := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '|' })
	result := make([]string, 0, minInt(len(items), maxItems))
	used := 0
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		extra := len(item)
		if len(result) > 0 {
			extra++
		}
		if len(result) >= maxItems || used+extra > maxChars {
			break
		}
		result = append(result, item)
		used += extra
	}
	return strings.Join(result, ", ")
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func wordBoostPrompt(spec model.StreamSpec, candidate model.Candidate, metadataOnly bool) string {
	var builder strings.Builder
	if metadataOnly {
		builder.WriteString("Fill only the missing pronunciation and rhyme metadata for this vocabulary word.\n")
		builder.WriteString("Do not rewrite or include an example sentence. Return JSON only as {\"pronunciation\":\"/.../\",\"rhymes\":[\"...\"]}.\n")
		builder.WriteString("Put the pronunciation in standard IPA between slashes, e.g. \"/feɪn/\". Give 4-8 true, real, plain, common rhyming words. If the cited clue already has one of these values, copy it unchanged.\n\n")
	} else {
		builder.WriteString("Write one vivid example sentence for this vocabulary word.\n")
		builder.WriteString("Use creative license, but stay faithful to the meaning. Make it memorable, stylish, and natural.\n")
		builder.WriteString("Return JSON only as {\"sentence\":\"...\",\"pronunciation\":\"/.../\",\"rhymes\":[\"...\"]}. Give the example sentence in \"sentence\".\n")
		builder.WriteString("Provide \"pronunciation\" and \"rhymes\" only when the cited clues omit them. Put the pronunciation in standard IPA between slashes, e.g. \"/feɪn/\". Give 4-8 true, real, plain, common rhyming words. Do not add bullets, commentary, or more than one example sentence.\n\n")
	}
	fmt.Fprintf(&builder, "stream: %s\n", spec.ID)
	fmt.Fprintf(&builder, "word: %s\n", strings.TrimSpace(candidate.Title))
	if meaning := strings.TrimSpace(candidate.Metadata["meaning"]); meaning != "" {
		fmt.Fprintf(&builder, "meaning: %s\n", meaning)
	}
	if sentence := strings.TrimSpace(candidate.Metadata["sentence"]); sentence != "" {
		fmt.Fprintf(&builder, "current sentence: %s\n", sentence)
	}
	addWordBoostClue(&builder, candidate.Metadata, "definition")
	addWordBoostClue(&builder, candidate.Metadata, "etymology")
	addWordBoostClue(&builder, candidate.Metadata, "synonyms")
	addWordBoostClue(&builder, candidate.Metadata, "antonyms")
	addWordBoostClue(&builder, candidate.Metadata, "examples")
	addWordBoostClue(&builder, candidate.Metadata, "translations")
	addWordBoostClue(&builder, candidate.Metadata, "rhymes")
	for _, key := range sortedStringKeys(candidate.Metadata) {
		switch key {
		case "word", "meaning", "sentence", "definition", "etymology", "synonyms", "antonyms", "examples", "translations", "rhymes", "sentence_original":
			continue
		}
		if value := strings.TrimSpace(candidate.Metadata[key]); value != "" {
			fmt.Fprintf(&builder, "%s: %s\n", key, value)
		}
	}
	return builder.String()
}

func addWordBoostClue(builder *strings.Builder, metadata map[string]string, key string) {
	if value := strings.TrimSpace(metadata[key]); value != "" {
		fmt.Fprintf(builder, "%s: %s\n", key, value)
	}
}

func sortedStringKeys(metadata map[string]string) []string {
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
