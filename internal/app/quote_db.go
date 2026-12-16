// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	"textaday/internal/model"
	"textaday/internal/selection"
)

const (
	quoteDBAuthorCapBase = 22
	quoteDBWindowSize    = 40
	quoteDBWindowPerTerm = 3
)

// quoteDBAuthorPolicy is one relaxation rung: cooldown in days and lifetime cap.
type quoteDBAuthorPolicy struct {
	cooldownDays int
	cap          int
}

// Ladder keeps a daily pick possible as the corpus drains while still limiting
// how often one author appears. Base is 20 quotes per author over their whole
// lifetime and no repeat within 90 days.
var quoteDBAuthorLadder = []quoteDBAuthorPolicy{
	{90, quoteDBAuthorCapBase},
	{30, quoteDBAuthorCapBase},
	{10, quoteDBAuthorCapBase},
	{3, quoteDBAuthorCapBase},
	{0, quoteDBAuthorCapBase},
	{0, 25},
	{0, 1 << 30},
}

type quoteDBHistory struct {
	shownAt map[string]time.Time
}

func (s *Service) isQuoteDBSource(spec model.StreamSpec) bool {
	return normalizeKind(spec.Source.Kind) == "quote_db"
}

func (s *Service) quoteDBSeen(streamID, roomID string) map[string]bool {
	seen := map[string]bool{}
	for _, rec := range s.store.SelectionsFor(streamID, roomID) {
		if rec.Status == "shown" {
			seen[rec.ItemID] = true
		}
	}
	return seen
}

func (s *Service) quoteDBHistory(streamID, roomID string) (map[string]bool, map[string]int, map[string]time.Time) {
	seen := map[string]bool{}
	counts := map[string]int{}
	last := map[string]time.Time{}
	for _, rec := range s.store.SelectionsFor(streamID, roomID) {
		if rec.Status != "shown" {
			continue
		}
		seen[rec.ItemID] = true
		author := strings.ToLower(strings.TrimSpace(rec.Metadata["author"]))
		if author == "" {
			author = strings.ToLower(strings.TrimSpace(rec.Title))
		}
		counts[author]++
		at := rec.ShownAt
		if at.IsZero() {
			at = rec.SelectedAt
		}
		if at.After(last[author]) {
			last[author] = at
		}
	}
	return seen, counts, last
}

func candidateAuthor(candidate model.Candidate) string {
	if author := strings.TrimSpace(candidate.Metadata["author"]); author != "" {
		return strings.ToLower(author)
	}
	return strings.ToLower(strings.TrimSpace(candidate.Title))
}

func candidateScore(candidate model.Candidate) float64 {
	if raw := strings.TrimSpace(candidate.Metadata["score"]); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
			return parsed
		}
	}
	if candidate.Weight > 0 {
		return candidate.Weight
	}
	return 1
}

func quoteDBEligible(now time.Time, pool []model.Candidate, seen map[string]bool, counts map[string]int, last map[string]time.Time, policy quoteDBAuthorPolicy, neverShow map[string]bool) []model.Candidate {
	cutoff := now.AddDate(0, 0, -policy.cooldownDays)
	out := make([]model.Candidate, 0, len(pool))
	for _, candidate := range pool {
		if candidate.ItemID == "" || seen[candidate.ItemID] || neverShow[candidate.ItemID] {
			continue
		}
		author := candidateAuthor(candidate)
		if counts[author] >= policy.cap {
			continue
		}
		if policy.cooldownDays > 0 {
			if at, ok := last[author]; ok && at.After(cutoff) {
				continue
			}
		}
		out = append(out, candidate)
	}
	return out
}

func weightedQuoteChoice(candidates []model.Candidate, rnd *rand.Rand) model.Candidate {
	var total float64
	weights := make([]float64, len(candidates))
	for i, candidate := range candidates {
		w := candidateScore(candidate) - 2
		if w < 1 {
			w = 1
		}
		w = w * w
		weights[i] = w
		total += w
	}
	if total <= 0 {
		return candidates[rnd.Intn(len(candidates))]
	}
	roll := rnd.Float64() * total
	acc := 0.0
	for i, w := range weights {
		acc += w
		if roll <= acc {
			return candidates[i]
		}
	}
	return candidates[len(candidates)-1]
}

// pickQuoteDBCandidate picks the next quote from a vetted corpus. It never
// repeats a quote, caps each author over their lifetime, and relaxes the
// cooldown ladder only when the base policy leaves nothing eligible.
func (s *Service) pickQuoteDBCandidate(ctx context.Context, now time.Time, spec model.StreamSpec, candidates []model.Candidate, state model.StreamState, useTrends bool) (model.Candidate, selection.Decision, []string, bool, error) {
	seen, counts, last := s.quoteDBHistory(spec.ID, s.selectionRoomID(spec))
	neverShow := map[string]bool{}
	for _, candidate := range candidates {
		if s.store.NeverShow(candidate.ItemID) {
			neverShow[candidate.ItemID] = true
		}
	}
	var eligible []model.Candidate
	for _, policy := range quoteDBAuthorLadder {
		eligible = quoteDBEligible(now, candidates, seen, counts, last, policy, neverShow)
		if len(eligible) > 0 {
			break
		}
	}
	if len(eligible) == 0 {
		return model.Candidate{}, selection.Decision{}, state.Pending, true, errors.New("no eligible quote")
	}
	if useTrends && s.trendsConfigured() {
		if choice, decision, pending, ok := s.pickTrendingQuoteCandidate(ctx, now, spec, eligible, state); ok {
			return choice, decision, pending, true, nil
		}
	}
	rnd := rand.New(rand.NewSource(now.UnixNano()))
	choice := weightedQuoteChoice(eligible, rnd)
	decision := selection.Decision{Pool: "eligible", Reason: "weighted quality pick"}
	s.logf("quote db pick: candidate=%s author=%q score=%.1f eligible=%d", choice.ItemID, choice.Metadata["author"], candidateScore(choice), len(eligible))
	return choice, decision, state.Pending, true, nil
}

func quoteTrendTokens(candidate model.Candidate) map[string]struct{} {
	values := []string{candidate.Metadata["quote"], candidate.Metadata["author"], candidate.Metadata["work"], candidate.Metadata["tags"], candidate.Metadata["theme"]}
	text := strings.ToLower(strings.Join(values, " "))
	tokens := map[string]struct{}{}
	for _, token := range strings.FieldsFunc(text, func(r rune) bool { return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') }) {
		if len(token) > 2 {
			tokens[token] = struct{}{}
		}
	}
	return tokens
}

func quoteTrendMatch(candidate model.Candidate, terms []trendsTerm) (float64, []string) {
	tokens := quoteTrendTokens(candidate)
	score := 0.0
	matches := make([]string, 0, 3)
	tags := " " + strings.ToLower(candidate.Metadata["tags"]) + " "
	for _, term := range terms {
		termText := strings.ToLower(strings.TrimSpace(term.Term))
		if termText == "" {
			continue
		}
		matched := false
		if strings.Contains(tags, " "+termText+" ") || strings.Contains(tags, termText+",") {
			matched = true
			score += term.Score * 2
		} else if trendTokenMatches(tokens, termText) {
			matched = true
			score += term.Score
		}
		if matched {
			matches = append(matches, term.Term)
		}
	}
	return score, matches
}

// pickTrendingQuoteCandidate mirrors the word-of-the-day trends path: build a
// window of trend-matching eligible quotes, let the model choose one, and fall
// back to deterministic selection on any failure or non-matching answer.
func (s *Service) pickTrendingQuoteCandidate(ctx context.Context, now time.Time, spec model.StreamSpec, eligible []model.Candidate, state model.StreamState) (model.Candidate, selection.Decision, []string, bool) {
	apiKey, endpoints := s.wordBoostEndpoints()
	if apiKey == "" {
		s.logf("quote trends skipped: no AI key")
		return model.Candidate{}, selection.Decision{}, state.Pending, false
	}
	snapshot, err := s.fetchTrends(ctx)
	s.observeTrendsStatus(ctx, now, snapshot, err)
	if err != nil || len(snapshot.Terms) == 0 {
		if err != nil {
			s.logf("quote trends skipped: %v", err)
		} else {
			s.logf("quote trends skipped: no usable terms")
		}
		return model.Candidate{}, selection.Decision{}, state.Pending, false
	}
	if len(snapshot.Terms) > trendsRelevanceTerms {
		snapshot.Terms = snapshot.Terms[:trendsRelevanceTerms]
	}
	type rankedQuote struct {
		candidate model.Candidate
		score     float64
		index     int
	}
	ranked := make([]rankedQuote, 0)
	for i, candidate := range eligible {
		score, _ := quoteTrendMatch(candidate, snapshot.Terms)
		if score > 0 {
			ranked = append(ranked, rankedQuote{candidate: candidate, score: score, index: i})
		}
	}
	if len(ranked) == 0 {
		s.logf("quote trends skipped: no eligible quote matches trends")
		return model.Candidate{}, selection.Decision{}, state.Pending, false
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].index < ranked[j].index
	})
	window := make([]model.Candidate, 0, quoteDBWindowSize)
	perTerm := map[string]int{}
	for _, item := range ranked {
		if len(window) >= quoteDBWindowSize {
			break
		}
		if len(window) > 0 && perTerm[strings.ToLower(item.candidate.Metadata["tags"])] >= quoteDBWindowPerTerm*4 {
			continue
		}
		perTerm[strings.ToLower(item.candidate.Metadata["tags"])]++
		window = append(window, item.candidate)
	}
	choice, err := s.chooseTrendingQuoteCandidate(ctx, apiKey, endpoints, snapshot, window)
	if err != nil || choice.ItemID == "" {
		if err != nil {
			s.logf("quote trends skipped: ranking failed: %v", err)
		} else {
			s.logf("quote trends skipped: model chose no candidate")
		}
		return model.Candidate{}, selection.Decision{}, state.Pending, false
	}
	_, matches := quoteTrendMatch(choice, snapshot.Terms)
	if len(matches) == 0 {
		s.logf("quote trends skipped: model chose %q without a trend match", choice.ItemID)
		return model.Candidate{}, selection.Decision{}, state.Pending, false
	}
	if len(matches) > 5 {
		matches = matches[:5]
	}
	reason := "trending relevance: " + strings.Join(matches, ", ")
	pending := updateTrendingPending(state.Pending, window, choice.ItemID)
	return choice, selection.Decision{Pool: "trending", Reason: reason}, pending, true
}

func (s *Service) chooseTrendingQuoteCandidate(ctx context.Context, apiKey string, endpoints []aiEndpoint, snapshot trendsSnapshot, window []model.Candidate) (model.Candidate, error) {
	var prompt strings.Builder
	prompt.WriteString("Trend terms:\n")
	for i, term := range snapshot.Terms {
		if i >= trendsPromptTerms {
			break
		}
		prompt.WriteString("- " + term.Term + "\n")
	}
	prompt.WriteString("\nCandidate quotes:\n")
	for _, candidate := range window {
		prompt.WriteString(fmt.Sprintf("[%s] %q — %s", candidate.ItemID, candidate.Metadata["quote"], candidate.Metadata["author"]))
		if work := candidate.Metadata["work"]; work != "" {
			prompt.WriteString(" (" + work + ")")
		}
		if tags := candidate.Metadata["tags"]; tags != "" {
			prompt.WriteString(" tags: " + tags)
		}
		prompt.WriteString("\n")
	}
	var lastErr error
	for _, endpoint := range endpoints {
		for attempt := 0; attempt < 2; attempt++ {
			requestBody := chatCompletionRequest{
				Model:       endpoint.Model,
				Temperature: 0,
				TopP:        1,
				MaxTokens:   1024,
				Messages: []chatMessage{
					{Role: "system", Content: "You choose one quote of the day relevant to at least one trend term. The quote must genuinely relate to the trend's meaning, not merely share a word. Prefer a quote with wit, insight, or literary value that stands alone. Choose only from the candidate ids. Reply with JSON only: {\"id\":\"<candidate id>\"} or {\"id\":\"\"} if none fit."},
					{Role: "user", Content: prompt.String()},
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
			choice, err := decodeTrendingChoice(content, window)
			if err != nil {
				lastErr = err
				continue
			}
			return choice, nil
		}
	}
	return model.Candidate{}, lastErr
}

// routeQuoteDBStream lets manual Next share the same quote-db selection path.
func (s *Service) pickNextQuoteDB(ctx context.Context, now time.Time, spec model.StreamSpec, candidates []model.Candidate, state model.StreamState) (model.Candidate, selection.Decision, error) {
	choice, decision, _, _, err := s.pickQuoteDBCandidate(ctx, now, spec, candidates, state, true)
	return choice, decision, err
}
