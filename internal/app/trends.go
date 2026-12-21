// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"textaday/internal/model"
	"textaday/internal/selection"
)

const (
	trendsStatusCacheKey = "trends-source-status"
	trendsWindowSize     = 40
	trendsPendingLimit   = 120
	trendsPromptTerms    = 20
	trendsRelevanceTerms = 20
	trendsWindowPerTerm  = 3
)

type trendsSnapshot struct {
	GeneratedAt time.Time                     `json:"generated_at"`
	Terms       []trendsTerm                  `json:"terms"`
	Sources     map[string]trendsSourceStatus `json:"sources"`
}

type trendsTerm struct {
	Term    string   `json:"term"`
	Score   float64  `json:"score"`
	Sources []string `json:"sources"`
}

type trendsSourceStatus struct {
	OK    bool   `json:"ok"`
	Items int    `json:"items"`
	Error string `json:"error"`
}

func (s *Service) trendsConfigured() bool {
	return strings.TrimSpace(s.config.TrendsURL) != "" && strings.TrimSpace(s.config.TrendsToken) != ""
}

func (s *Service) fetchTrends(ctx context.Context) (trendsSnapshot, error) {
	url := strings.TrimRight(strings.TrimSpace(s.config.TrendsURL), "/") + "/v1/trends"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return trendsSnapshot{}, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.config.TrendsToken))
	request.Header.Set("Accept", "application/json")
	client := s.quoteJudgeClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return trendsSnapshot{}, fmt.Errorf("fetch trends: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return trendsSnapshot{}, fmt.Errorf("fetch trends: %s: %s", response.Status, strings.TrimSpace(string(message)))
	}
	var snapshot trendsSnapshot
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&snapshot); err != nil {
		return trendsSnapshot{}, fmt.Errorf("decode trends: %w", err)
	}
	return snapshot, nil
}

func (s *Service) observeTrendsStatus(ctx context.Context, now time.Time, snapshot trendsSnapshot, fetchErr error) {
	current := trendsStatusSignature(snapshot, fetchErr)
	previous, ok, _ := s.store.CachedRequest(trendsStatusCacheKey, now)
	if ok && previous == current {
		return
	}
	allOK := fetchErr == nil && len(snapshot.Terms) > 0 && sourcesAllOK(snapshot)
	if allOK && (!ok || previous == "") {
		_ = s.store.CacheRequestSuccess(trendsStatusCacheKey, current)
		return
	}
	message := trendsStatusMessage(snapshot, fetchErr, allOK)
	notifier, supported := s.poster.(interface {
		NotifyManagement(context.Context, string) error
	})
	if !supported {
		s.logf("trends notification skipped: poster does not support management notices")
		_ = s.store.CacheRequestSuccess(trendsStatusCacheKey, current)
		return
	}
	notifyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := notifier.NotifyManagement(notifyCtx, message); err != nil {
		s.logf("trends notification failed: %v", err)
		return
	}
	s.logf("trends notification sent: %s", message)
	_ = s.store.CacheRequestSuccess(trendsStatusCacheKey, current)
}

func sourcesAllOK(snapshot trendsSnapshot) bool {
	if len(snapshot.Sources) == 0 {
		return false
	}
	for _, source := range snapshot.Sources {
		if !source.OK {
			return false
		}
	}
	return true
}

func trendsStatusSignature(snapshot trendsSnapshot, fetchErr error) string {
	if fetchErr != nil {
		return "service=down"
	}
	keys := make([]string, 0, len(snapshot.Sources))
	for key := range snapshot.Sources {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	for _, key := range keys {
		state := "ok"
		if !snapshot.Sources[key].OK {
			state = "fail"
		}
		parts = append(parts, key+"="+state)
	}
	if len(snapshot.Terms) == 0 {
		parts = append(parts, "terms=empty")
	}
	return strings.Join(parts, ",")
}

func trendsStatusMessage(snapshot trendsSnapshot, fetchErr error, allOK bool) string {
	if fetchErr != nil {
		return fmt.Sprintf("Trends signal unavailable: %v. Word of the day will use normal selection.", fetchErr)
	}
	if allOK {
		return "Trends signal recovered."
	}
	keys := make([]string, 0, len(snapshot.Sources))
	for key := range snapshot.Sources {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		source := snapshot.Sources[key]
		if source.OK {
			parts = append(parts, key+"=ok")
			continue
		}
		detail := source.Error
		if detail == "" {
			detail = "unavailable"
		}
		parts = append(parts, key+"="+detail)
	}
	if len(snapshot.Terms) == 0 {
		parts = append(parts, "no usable terms")
	}
	return fmt.Sprintf("Trends signal degraded: %s. Word of the day will use normal selection when no terms are available.", strings.Join(parts, "; "))
}

func (s *Service) pickTrendingWordCandidate(ctx context.Context, now time.Time, spec model.StreamSpec, candidates []model.Candidate, state model.StreamState) (model.Candidate, selection.Decision, []string, bool, error) {
	fallback := func() (model.Candidate, selection.Decision, []string, bool, error) {
		choice, decision, err := s.selector.PickForward(now, spec.ID, s.selectionRoomID(spec), candidates, s.store, spec.Selection.FreshFirst, repeatDelay(spec), state.LastItemID)
		return choice, decision, state.Pending, true, err
	}
	if strings.TrimSpace(s.config.TextADayAIAPIKey) == "" {
		s.logf("trends bias skipped: word AI key is not configured")
		return fallback()
	}
	snapshot, err := s.fetchTrends(ctx)
	s.observeTrendsStatus(ctx, now, snapshot, err)
	if err != nil {
		s.logf("trends bias skipped: %v", err)
		return fallback()
	}
	if len(snapshot.Terms) == 0 {
		s.logf("trends bias skipped: no usable terms")
		return fallback()
	}
	if len(snapshot.Terms) > trendsRelevanceTerms {
		snapshot.Terms = snapshot.Terms[:trendsRelevanceTerms]
	}
	window, pending, pendingSet := s.trendingWindow(now, spec, candidates, state, snapshot.Terms)
	if len(window) == 0 {
		s.logf("trends bias skipped: no eligible window")
		return fallback()
	}
	choice, err := s.chooseTrendingCandidate(ctx, snapshot, window)
	if err != nil {
		s.logf("trends bias skipped: candidate ranking failed: %v", err)
		return fallback()
	}
	if choice.ItemID == "" {
		s.logf("trends bias skipped: model chose no candidate")
		return fallback()
	}
	matchedTerms := candidateTrendTerms(choice, snapshot.Terms)
	if len(matchedTerms) == 0 {
		s.logf("trends bias skipped: model selected %q without a trend match", choice.ItemID)
		return fallback()
	}
	_, wasPending := pendingSet[choice.ItemID]
	newPending := updateTrendingPending(pending, window, choice.ItemID)
	reason := "trending relevance"
	reason += ": " + strings.Join(matchedTerms, ", ")
	advance := !wasPending && candidateAfter(candidates, state.LastItemID, choice.ItemID)
	return choice, selection.Decision{Pool: "trending", Reason: reason}, newPending, advance, nil
}

func candidateAfter(candidates []model.Candidate, lastItemID string, chosenItemID string) bool {
	if lastItemID == "" || chosenItemID == "" {
		return true
	}
	lastIndex, chosenIndex := -1, -1
	for index, candidate := range candidates {
		if candidate.ItemID == lastItemID {
			lastIndex = index
		}
		if candidate.ItemID == chosenItemID {
			chosenIndex = index
		}
	}
	if lastIndex < 0 || chosenIndex < 0 {
		return true
	}
	return chosenIndex > lastIndex
}

func (s *Service) trendingWindow(now time.Time, spec model.StreamSpec, candidates []model.Candidate, state model.StreamState, terms []trendsTerm) ([]model.Candidate, []string, map[string]struct{}) {
	eligible := make(map[string]model.Candidate, len(candidates))
	for _, candidate := range candidates {
		if s.wordCandidateEligible(now, spec, candidate) {
			eligible[candidate.ItemID] = candidate
		}
	}
	pending := make([]string, 0, len(state.Pending))
	pendingSet := make(map[string]struct{}, len(state.Pending))
	for _, itemID := range state.Pending {
		if _, seen := pendingSet[itemID]; seen {
			continue
		}
		if _, ok := eligible[itemID]; !ok {
			continue
		}
		pending = append(pending, itemID)
		pendingSet[itemID] = struct{}{}
	}
	type scored struct {
		candidate model.Candidate
		score     float64
		index     int
	}
	ranked := make([]scored, 0)
	for index, candidate := range candidates {
		if _, ok := eligible[candidate.ItemID]; !ok {
			continue
		}
		score, _ := candidateTrendMatch(candidate, terms)
		if score <= 0 {
			continue
		}
		ranked = append(ranked, scored{candidate: candidate, score: score, index: index})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].index < ranked[j].index
	})
	window := make([]model.Candidate, 0, trendsWindowSize)
	selected := make(map[string]struct{}, len(ranked))
	perTerm := make(map[string]int, len(terms))
	for _, item := range ranked {
		if len(window) >= trendsWindowSize {
			break
		}
		_, matches := candidateTrendMatch(item.candidate, terms)
		if len(matches) == 0 || perTerm[matches[0]] >= trendsWindowPerTerm {
			continue
		}
		perTerm[matches[0]]++
		selected[item.candidate.ItemID] = struct{}{}
		window = append(window, item.candidate)
	}
	for _, item := range ranked {
		if len(window) >= trendsWindowSize {
			break
		}
		if _, ok := selected[item.candidate.ItemID]; ok {
			continue
		}
		window = append(window, item.candidate)
	}
	return window, pending, pendingSet
}

func (s *Service) wordCandidateEligible(now time.Time, spec model.StreamSpec, candidate model.Candidate) bool {
	if candidate.ItemID == "" {
		return false
	}
	if s.store.NeverShow(candidate.ItemID) {
		return false
	}
	fingerprint := candidate.Fingerprint()
	if fingerprint != "" && s.store.NeverShowFingerprint(spec.ID, s.selectionRoomID(spec), fingerprint) {
		return false
	}
	seenAt, seen := s.store.SeenAt(spec.ID, s.selectionRoomID(spec), candidate.ItemID)
	if fingerprint != "" {
		if fingerprintSeenAt, fingerprintSeen := s.store.SeenFingerprint(spec.ID, s.selectionRoomID(spec), fingerprint); fingerprintSeen {
			seenAt, seen = fingerprintSeenAt, true
		}
	}
	return !seen || now.Sub(seenAt) >= repeatDelay(spec)
}

func updateTrendingPending(pending []string, window []model.Candidate, chosen string) []string {
	seen := make(map[string]struct{}, len(pending)+len(window))
	result := make([]string, 0, len(pending)+len(window))
	for _, itemID := range pending {
		if itemID == chosen {
			continue
		}
		if _, duplicate := seen[itemID]; duplicate {
			continue
		}
		seen[itemID] = struct{}{}
		result = append(result, itemID)
	}
	for _, candidate := range window {
		if candidate.ItemID == chosen {
			continue
		}
		if _, duplicate := seen[candidate.ItemID]; duplicate {
			continue
		}
		seen[candidate.ItemID] = struct{}{}
		result = append(result, candidate.ItemID)
	}
	if len(result) > trendsPendingLimit {
		result = result[:trendsPendingLimit]
	}
	return result
}

func candidateTrendMatch(candidate model.Candidate, terms []trendsTerm) (float64, []string) {
	tokens := candidateTrendTokens(candidate)
	score := 0.0
	matches := make([]string, 0, 3)
	for _, term := range terms {
		if term.Term == "" {
			continue
		}
		if trendTokenMatches(tokens, term.Term) {
			score += term.Score
			matches = append(matches, term.Term)
		}
	}
	return score, matches
}

func candidateTrendTerms(candidate model.Candidate, terms []trendsTerm) []string {
	_, matches := candidateTrendMatch(candidate, terms)
	if len(matches) > 5 {
		matches = matches[:5]
	}
	return matches
}

func candidateTrendTokens(candidate model.Candidate) map[string]struct{} {
	values := []string{candidate.Title, candidate.Body, candidate.Metadata["word"], candidate.Metadata["definition"], candidate.Metadata["meaning"], candidate.Metadata["synonyms"], candidate.Metadata["semantic_field"], candidate.Metadata["sentence"], candidate.Metadata["event_text"]}
	text := strings.ToLower(strings.Join(values, " "))
	tokens := make(map[string]struct{})
	for _, token := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		tokens[token] = struct{}{}
	}
	return tokens
}

func trendTokenMatches(tokens map[string]struct{}, term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return false
	}
	for token := range tokens {
		if token == term || token == term+"s" || token == term+"es" || token+"s" == term || token+"es" == term {
			return true
		}
	}
	return false
}

func (s *Service) chooseTrendingCandidate(ctx context.Context, snapshot trendsSnapshot, candidates []model.Candidate) (model.Candidate, error) {
	apiKey, endpoints := s.wordBoostEndpoints()
	if apiKey == "" {
		return model.Candidate{}, errors.New("word AI key is not configured")
	}
	if len(endpoints) == 0 {
		return model.Candidate{}, errors.New("word AI configuration is missing endpoints")
	}
	prompt := trendingPrompt(snapshot, candidates)
	var lastErr error
	for _, endpoint := range endpoints {
		for attempt := 0; attempt < 2; attempt++ {
			requestBody := chatCompletionRequest{
				Model:       endpoint.Model,
				Temperature: 0,
				TopP:        1,
				MaxTokens:   2048 * (attempt + 1),
				Messages: []chatMessage{
					{Role: "system", Content: "You choose one vocabulary word of the day for an adult learning stream. The word must be genuinely relevant to at least one trend term and worth learning. Do not treat a lexical match as relevance: a word whose only connection is an unrelated sense (for example a medical attack and a cyberattack) is not relevant. Prefer specific, uncommon words over generic news words. Choose only from the candidate ids. Reply with JSON only: {\"id\":\"<candidate id>\"} or {\"id\":\"\"} if none fit."},
					{Role: "user", Content: prompt},
				},
			}
			var response chatCompletionResponse
			if err := s.chatCompletion(ctx, apiKey, endpoint.APIURL, requestBody, &response); err != nil {
				lastErr = fmt.Errorf("model %s on %s: %w", endpoint.Model, endpoint.APIURL, err)
				continue
			}
			if len(response.Choices) == 0 {
				lastErr = errors.New("AI response did not include choices")
				continue
			}
			content, err := chatResponseContent(response.Choices[0].Message)
			if err != nil {
				lastErr = err
				continue
			}
			if strings.TrimSpace(content) == "" {
				lastErr = errors.New("AI response was empty")
				s.logf("trends ranking empty response model=%q attempt=%d", endpoint.Model, attempt+1)
				continue
			}
			choice, err := decodeTrendingChoice(content, candidates)
			if err != nil {
				lastErr = err
				s.logf("trends ranking decode failed model=%q content=%q error=%v", endpoint.Model, content, err)
				continue
			}
			s.logf("trends ranking selected item=%q model=%q", choice.ItemID, endpoint.Model)
			return choice, nil
		}
	}
	return model.Candidate{}, lastErr
}

func trendingPrompt(snapshot trendsSnapshot, candidates []model.Candidate) string {
	terms := make([]string, 0, trendsPromptTerms)
	for _, term := range snapshot.Terms {
		if len(terms) >= trendsPromptTerms {
			break
		}
		terms = append(terms, term.Term)
	}
	var builder strings.Builder
	builder.WriteString("Today's trend terms: ")
	builder.WriteString(strings.Join(terms, ", "))
	builder.WriteString("\n\nCandidates:\n")
	for index, candidate := range candidates {
		definition := strings.TrimSpace(candidate.Metadata["definition"])
		if len(definition) > 280 {
			definition = definition[:280] + "..."
		}
		_, matches := candidateTrendMatch(candidate, snapshot.Terms)
		fmt.Fprintf(&builder, "%d. id=%q word=%q pos=%q difficulty=%q tier=%q literary_score=%q trend_match=%q definition=%q\n",
			index+1,
			candidate.ItemID,
			candidate.Title,
			candidate.Metadata["part_of_speech"],
			candidate.Metadata["difficulty"],
			candidate.Metadata["tier"],
			candidate.Metadata["literary_score"],
			strings.Join(matches, ","),
			definition,
		)
	}
	builder.WriteString("\nPick exactly one candidate id that is directly relevant to a trend term. Do not stretch relevance. Return JSON only.")
	return builder.String()
}

func decodeTrendingChoice(raw string, candidates []model.Candidate) (model.Candidate, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return model.Candidate{}, errors.New("AI response was empty")
	}
	byID := make(map[string]model.Candidate, len(candidates))
	byWord := make(map[string]model.Candidate, len(candidates))
	for _, candidate := range candidates {
		byID[strings.ToLower(candidate.ItemID)] = candidate
		byWord[strings.ToLower(candidate.Title)] = candidate
	}
	payload := raw
	if start := strings.Index(payload, "{"); start >= 0 {
		payload = payload[start:]
	}
	if end := strings.LastIndex(payload, "}"); end >= 0 {
		payload = payload[:end+1]
	}
	var decision struct {
		ID   string `json:"id"`
		Word string `json:"word"`
	}
	if err := json.Unmarshal([]byte(payload), &decision); err == nil {
		value := strings.TrimSpace(decision.ID)
		if value == "" {
			value = strings.TrimSpace(decision.Word)
		}
		if value == "" || strings.EqualFold(value, "none") {
			return model.Candidate{}, nil
		}
		if candidate, ok := byID[strings.ToLower(value)]; ok {
			return candidate, nil
		}
		if candidate, ok := byWord[strings.ToLower(value)]; ok {
			return candidate, nil
		}
		if index, err := strconv.Atoi(value); err == nil && index >= 1 && index <= len(candidates) {
			return candidates[index-1], nil
		}
		return model.Candidate{}, fmt.Errorf("AI selected unknown candidate %q", value)
	}
	lower := strings.ToLower(raw)
	for _, candidate := range candidates {
		if strings.Contains(lower, strings.ToLower(candidate.ItemID)) || strings.Contains(lower, strings.ToLower(candidate.Title)) {
			return candidate, nil
		}
	}
	return model.Candidate{}, errors.New("AI response did not name a candidate")
}

func trendsTermSummary(terms []trendsTerm) string {
	values := make([]string, 0, 3)
	for _, term := range terms {
		if len(values) >= 3 {
			break
		}
		values = append(values, term.Term)
	}
	return strings.Join(values, ", ")
}
