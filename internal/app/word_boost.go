package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"textaday/internal/model"
	"textaday/internal/textadayfeed"
)

func (s *Service) isWordSource(spec model.StreamSpec) bool {
	switch normalizeKind(spec.Source.Kind) {
	case "vocab_csv", "vocab":
		return true
	default:
		return false
	}
}

func (s *Service) boostWordCandidate(ctx context.Context, spec model.StreamSpec, candidate model.Candidate) (model.Candidate, bool, error) {
	apiKey := strings.TrimSpace(s.config.TextADayOpenRouterAPIKey)
	if apiKey == "" {
		return candidate, false, nil
	}
	baseURL := strings.TrimSpace(s.config.TextADayOpenRouterBaseURL)
	if baseURL == "" {
		baseURL = textadayfeed.DefaultOpenRouterBaseURL
	}
	modelName := strings.TrimSpace(s.config.TextADayOpenRouterModel)
	if modelName == "" {
		return candidate, false, errors.New("word OpenRouter model is required")
	}
	result, err := s.requestWordSentence(ctx, apiKey, baseURL, modelName, wordBoostPrompt(spec, candidate))
	if err != nil {
		return candidate, false, err
	}
	if result.Sentence == "" {
		return candidate, false, errors.New("empty word sentence boost")
	}
	boosted := applyWordSentenceBoost(candidate, result.Sentence)
	boosted.Metadata = cloneMetadata(boosted.Metadata)
	if len(result.Synonyms) > 0 {
		boosted.Metadata["synonyms"] = strings.Join(result.Synonyms, ", ")
	}
	if len(result.Antonyms) > 0 {
		boosted.Metadata["antonyms"] = strings.Join(result.Antonyms, ", ")
	}
	if len(result.Rhymes) > 0 {
		boosted.Metadata["rhymes"] = strings.Join(result.Rhymes, ", ")
	}
	return boosted, true, nil
}

type wordBoostResult struct {
	Sentence string   `json:"sentence"`
	Synonyms []string `json:"synonyms"`
	Antonyms []string `json:"antonyms"`
	Rhymes   []string `json:"rhymes"`
}

func (s *Service) requestWordSentence(ctx context.Context, apiKey, baseURL, modelName, prompt string) (wordBoostResult, error) {
	key := requestCacheKey("word-sentence", apiKey, baseURL, modelName, prompt)
	if cached, ok, backoff := s.cachedRequest(key, cacheNow()); ok {
		var result wordBoostResult
		if err := json.Unmarshal([]byte(cached), &result); err == nil {
			return result, nil
		}
		if strings.TrimSpace(cached) != "" {
			return wordBoostResult{Sentence: normalizeWordSentence(cached)}, nil
		}
	} else if backoff {
		return wordBoostResult{}, errors.New("word sentence request is in failure backoff")
	}
	requestBody := openRouterChatCompletionRequest{
		Model:       modelName,
		Temperature: 0.6,
		TopP:        1,
		MaxTokens:   120,
		Messages: []openRouterChatMessage{
			{Role: "system", Content: "You improve vocabulary example sentences. Return JSON only: {\"sentence\":\"...\"}. Keep the sentence faithful, vivid, and natural. If unsure, lightly polish the existing sentence rather than changing the meaning."},
			{Role: "user", Content: prompt},
		},
	}
	var response openRouterChatCompletionResponse
	if err := s.openRouterChatCompletion(ctx, apiKey, baseURL, requestBody, &response); err != nil {
		_ = s.cacheRequestFailure(key, cacheNow())
		return wordBoostResult{}, err
	}
	if len(response.Choices) == 0 {
		_ = s.cacheRequestFailure(key, cacheNow())
		return wordBoostResult{}, errors.New("openrouter response did not include choices")
	}
	result, err := decodeWordBoost(response.Choices[0].Message.Content)
	if err != nil {
		_ = s.cacheRequestFailure(key, cacheNow())
		return wordBoostResult{}, err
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

func decodeWordBoost(raw string) (wordBoostResult, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return wordBoostResult{}, errors.New("openrouter response was empty")
	}
	jsonText := raw
	if start, end := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}'); start >= 0 && end > start {
		jsonText = raw[start : end+1]
	}
	var result wordBoostResult
	if err := json.Unmarshal([]byte(jsonText), &result); err == nil && strings.TrimSpace(result.Sentence) != "" {
		result.Sentence = normalizeWordSentence(result.Sentence)
		return result, nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(jsonText), &payload); err == nil {
		result := wordBoostResult{
			Synonyms: wordListValue(payload["synonyms"]),
			Antonyms: wordListValue(payload["antonyms"]),
			Rhymes:   wordListValue(payload["rhymes"]),
		}
		for _, key := range []string{"sentence", "example", "text", "content", "output"} {
			if value, ok := payload[key]; ok {
				if sentence := strings.TrimSpace(fmt.Sprint(value)); sentence != "" {
					result.Sentence = normalizeWordSentence(sentence)
					return result, nil
				}
			}
		}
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
		return wordBoostResult{}, errors.New("openrouter response was empty")
	}
	return wordBoostResult{Sentence: normalizeWordSentence(raw)}, nil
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
	definition := firstWordMetadata(metadata, "definition", "meaning")
	sentence := strings.TrimSpace(metadata["sentence"])
	if sentence == "" {
		parts := strings.Split(candidate.Body, "\n\n")
		if len(parts) > 1 {
			sentence = strings.TrimSpace(parts[len(parts)-1])
		}
	}

	sections := make([]string, 0, 7)
	if definition != "" {
		sections = append(sections, wordSection("Definition", definition))
	}
	if meaning := strings.TrimSpace(metadata["meaning"]); meaning != "" && meaning != definition {
		sections = append(sections, wordSection("Meaning", meaning))
	}
	if etymology := strings.TrimSpace(metadata["etymology"]); etymology != "" {
		sections = append(sections, wordSection("Etymology", etymology))
	}
	if sentence != "" {
		sections = append(sections, wordSection("Example sentence", sentence))
	}
	thesaurus := formatThesaurus(metadata)
	if thesaurus == "" {
		thesaurus = "Synonyms · not listed in local dictionary"
	}
	sections = append(sections, wordSection("Thesaurus", thesaurus))
	if examples := compactWordList(metadata["examples"], 2, 320); examples != "" && examples != sentence {
		sections = append(sections, wordSection("More examples", examples))
	}
	rhymes := compactWordList(metadata["rhymes"], 8, 180)
	if rhymes == "" {
		rhymes = "♪ no close matches found"
	}
	sections = append(sections, wordSection("Rhymes", rhymes))
	if translations := compactWordList(metadata["translations"], 4, 240); translations != "" {
		sections = append(sections, wordSection("Translations", translations))
	}
	if len(sections) == 0 {
		return strings.TrimSpace(candidate.Body)
	}
	return strings.Join(sections, "\n\n")
}

func wordSection(label, value string) string {
	glyph := map[string]string{
		"Definition":       "◈",
		"Etymology":        "⌁",
		"Example sentence": "✎",
		"Thesaurus":        "↔",
		"More examples":    "⋯",
		"Rhymes":           "♫",
		"Translations":     "文",
	}[label]
	if glyph == "" {
		glyph = "•"
	}
	return glyph + " " + label + "\n" + strings.TrimSpace(value)
}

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
		parts = append(parts, "Synonyms: "+synonyms)
	}
	if antonyms := compactWordList(metadata["antonyms"], 6, 140); antonyms != "" {
		parts = append(parts, "Antonyms: "+antonyms)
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

func wordBoostPrompt(spec model.StreamSpec, candidate model.Candidate) string {
	var builder strings.Builder
	builder.WriteString("Write one vivid example sentence for this vocabulary word.\n")
	builder.WriteString("Use creative license, but stay faithful to the meaning. Make it memorable, stylish, and natural.\n")
	builder.WriteString("Return JSON only as {\"sentence\":\"...\",\"synonyms\":[\"...\"],\"antonyms\":[\"...\"],\"rhymes\":[\"...\"]}. Give 3-6 concise synonyms, 2-4 useful antonyms, and 4-8 genuine rhymes when known. Never invent a rhyme; use an empty array when unsure. Do not add bullets, commentary, or more than one example sentence.\n\n")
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
