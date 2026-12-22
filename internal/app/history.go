// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"textaday/internal/model"
)

const (
	defaultTodayInHistoryURL = "https://api.wikimedia.org/feed/v1/wikipedia/en/onthisday/selected/%02d/%02d"
	todayInHistoryUserAgent  = "text-a-day-bot/1.0 (+https://github.com/microchipster/text-a-day)"
	todayInHistoryMaxEvents  = 20
	todayInHistoryMinScore   = 8.0
	todayInHistoryTrendScore = 6.5
)

type historyPage struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type onThisDaySelected struct {
	Text  string `json:"text"`
	Year  int    `json:"year"`
	Pages []struct {
		Title         string        `json:"title"`
		Thumbnail     *historyImage `json:"thumbnail"`
		OriginalImage *historyImage `json:"originalimage"`
		ContentURLs   struct {
			Desktop struct {
				Page string `json:"page"`
			} `json:"desktop"`
		} `json:"content_urls"`
	} `json:"pages"`
}

type historyImage struct {
	Source string `json:"source"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type onThisDayResponse struct {
	Selected []onThisDaySelected `json:"selected"`
}

type historyDecision struct {
	Pick   string  `json:"pick"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

func (s *Service) isTodayInHistory(spec model.StreamSpec) bool {
	return spec.ID == "today-in-history" || normalizeKind(spec.Source.Kind) == "today_in_history"
}

func (s *Service) runTodayInHistory(ctx context.Context, spec model.StreamSpec, now time.Time) (string, error) {
	localNow := now
	if s.location != nil {
		localNow = now.In(s.location)
	}
	dateKey := localNow.Format("2006-01-02")
	candidates, err := s.fetchTodayInHistoryCandidates(ctx, spec, localNow, dateKey)
	if err != nil {
		return "", err
	}
	if len(candidates) == 0 {
		if err := s.markHistoryRun(ctx, spec, now, dateKey, "skipped: no events"); err != nil {
			return "", err
		}
		return "skipped today-in-history: no events for " + dateKey, nil
	}
	var trends []trendsTerm
	if s.trendsConfigured() {
		snapshot, fetchErr := s.fetchTrends(ctx)
		s.observeTrendsStatus(ctx, now, snapshot, fetchErr)
		if fetchErr != nil {
			s.logf("today-in-history: trends unavailable: %v", fetchErr)
		} else if len(snapshot.Terms) > trendsRelevanceTerms {
			trends = snapshot.Terms[:trendsRelevanceTerms]
		} else {
			trends = snapshot.Terms
		}
	}
	candidateList := make([]model.Candidate, 0, len(candidates))
	for i := range candidates {
		matches := []string{}
		if len(trends) > 0 {
			_, matches = candidateTrendMatch(candidates[i], trends)
		}
		candidates[i].Metadata["trend_matches"] = strings.Join(matches, ", ")
		candidateList = append(candidateList, candidates[i])
	}
	choice, judgeScore, reason, judgeErr := s.judgeTodayInHistory(ctx, candidateList, trends, localNow)
	if judgeErr != nil {
		s.logf("today-in-history: judge fallback: %v", judgeErr)
		choice, reason = heuristicTodayInHistoryPick(candidates, trends)
		if choice.ItemID == "" {
			if err := s.markHistoryRun(ctx, spec, now, dateKey, "skipped: judge unavailable, no trend match"); err != nil {
				return "", err
			}
			return "skipped today-in-history: judge unavailable and no strong trend match", nil
		}
		judgeScore = 7.0
	}
	if choice.ItemID == "" {
		if err := s.markHistoryRun(ctx, spec, now, dateKey, "skipped: judge picked none"); err != nil {
			return "", err
		}
		return "skipped today-in-history: judge found nothing compelling", nil
	}
	matches := splitTrendMatches(choice.Metadata["trend_matches"])
	totalScore := judgeScore
	if len(matches) > 0 {
		boost := 2.0
		if len(matches) > 1 {
			boost = 3.0
		}
		totalScore += boost
	}
	qualifies := totalScore >= todayInHistoryMinScore || (len(matches) > 0 && judgeScore >= todayInHistoryTrendScore)
	if !qualifies {
		if err := s.markHistoryRun(ctx, spec, now, dateKey, fmt.Sprintf("skipped: score %.1f below threshold", totalScore)); err != nil {
			return "", err
		}
		return fmt.Sprintf("skipped today-in-history: %s scored %.1f (%s)", choice.ItemID, totalScore, reason), nil
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		return "", err
	}
	raw := rawCandidate(spec, choice)
	rendered := renderCandidate(spec, raw, now)
	post := rendered.AsPost(spec.ID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		return "", err
	}
	rec := model.SelectionRecord{
		StreamID:           spec.ID,
		RoomID:             roomID,
		SourceID:           raw.SourceID,
		ItemID:             raw.ItemID,
		ContentFingerprint: raw.Fingerprint(),
		Title:              raw.Title,
		Body:               raw.Body,
		Messages:           append([]string(nil), raw.Messages...),
		Status:             "shown",
		Reason:             fmt.Sprintf("today-in-history judge=%.1f trend_matches=%d: %s", judgeScore, len(matches), reason),
		SelectedAt:         now.UTC(),
		ShownAt:            now.UTC(),
		Weight:             raw.Weight,
		Metadata:           raw.Metadata,
	}
	if err := s.store.RecordSelection(rec); err != nil {
		return "", err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	state.RoomID = roomID
	state.SpaceID = spec.Room.SpaceID
	state.LastRunAt = now.UTC()
	state.LastItemID = raw.ItemID
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	state.Progress["day_key"] = dateKey
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	s.logger.Printf("stream %s: posted history event %s (score=%.1f matches=%v)", spec.ID, raw.ItemID, totalScore, matches)
	return fmt.Sprintf("posted %s to %s (%s)", spec.ID, roomID, raw.ItemID), nil
}

func splitTrendMatches(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (s *Service) markHistoryRun(ctx context.Context, spec model.StreamSpec, now time.Time, dateKey, reason string) error {
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	state.RoomID = s.selectionRoomID(spec)
	state.SpaceID = spec.Room.SpaceID
	state.LastRunAt = now.UTC()
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	state.Progress["day_key"] = dateKey
	state.Progress["last_skip_reason"] = reason
	if err := s.store.UpdateStreamState(state); err != nil {
		return err
	}
	s.logger.Printf("stream %s: %s", spec.ID, reason)
	return nil
}

func pickHistoryImage(original, thumbnail *historyImage) string {
	if original != nil && strings.TrimSpace(original.Source) != "" && original.Width > 0 && original.Height > 0 && original.Width*original.Height <= 12_000_000 {
		return strings.TrimSpace(original.Source)
	}
	if thumbnail != nil && strings.TrimSpace(thumbnail.Source) != "" {
		src := strings.TrimSpace(thumbnail.Source)
		// Ask Wikimedia for a larger thumbnail than the default 330px feed image.
		if strings.Contains(src, "/thumb/") {
			if idx := strings.Index(src, "px-"); idx > 0 {
				start := strings.LastIndex(src[:idx], "/")
				if start >= 0 {
					src = src[:start+1] + "1280px-" + src[idx+3:]
				}
			}
		}
		return src
	}
	if original != nil {
		return strings.TrimSpace(original.Source)
	}
	return ""
}

func (s *Service) fetchTodayInHistoryCandidates(ctx context.Context, spec model.StreamSpec, now time.Time, dateKey string) ([]model.Candidate, error) {
	urlTemplate := strings.TrimSpace(spec.Source.URL)
	if urlTemplate == "" {
		urlTemplate = defaultTodayInHistoryURL
	}
	requestURL := fmt.Sprintf(urlTemplate, int(now.Month()), now.Day())
	client := s.quoteJudgeClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", todayInHistoryUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch today-in-history: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch today-in-history: %s", resp.Status)
	}
	var payload onThisDayResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode today-in-history: %w", err)
	}
	events := append([]onThisDaySelected(nil), payload.Selected...)
	sort.SliceStable(events, func(i, j int) bool { return events[i].Year < events[j].Year })
	if len(events) > todayInHistoryMaxEvents {
		events = events[:todayInHistoryMaxEvents]
	}
	render := regexp.MustCompile(`(?s)<[^>]+>`)
	candidates := make([]model.Candidate, 0, len(events))
	for _, event := range events {
		text := strings.Join(strings.Fields(html.UnescapeString(render.ReplaceAllString(event.Text, " "))), " ")
		if len(text) < 24 {
			continue
		}
		pages := make([]historyPage, 0, len(event.Pages))
		links := make([]string, 0, len(event.Pages))
		seenLink := map[string]bool{}
		imageURL := ""
		imageTitle := ""
		for _, page := range event.Pages {
			link := strings.TrimSpace(page.ContentURLs.Desktop.Page)
			if link == "" || seenLink[link] {
				continue
			}
			seenLink[link] = true
			pages = append(pages, historyPage{Title: page.Title, URL: link})
			links = append(links, link)
			if imageURL == "" {
				imageURL = pickHistoryImage(page.OriginalImage, page.Thumbnail)
				if imageURL != "" {
					imageTitle = page.Title
				}
			}
		}
		body := text
		if len(links) > 0 {
			body += "\n\n" + strings.Join(links, "\n")
		}
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", dateKey, event.Year, text)))
		itemID := "oth-" + dateKey + "-" + hex.EncodeToString(sum[:])[:12]
		meta := map[string]string{
			"year":        fmt.Sprintf("%d", event.Year),
			"event_text":  text,
			"source":      "Wikimedia On this day",
			"source_date": dateKey,
		}
		if len(links) > 0 {
			meta["source_url"] = links[0]
		}
		if imageURL != "" {
			meta["image_url"] = imageURL
			meta["image_title"] = imageTitle
		}
		if marshaled, err := json.Marshal(pages); err == nil {
			meta["pages"] = string(marshaled)
		}
		candidates = append(candidates, model.Candidate{
			ItemID:   itemID,
			Title:    fmt.Sprintf("On this day in %d", event.Year),
			Body:     body,
			Weight:   1,
			Metadata: meta,
		})
	}
	return candidates, nil
}

func (s *Service) judgeTodayInHistory(ctx context.Context, candidates []model.Candidate, trends []trendsTerm, now time.Time) (model.Candidate, float64, string, error) {
	apiKey, endpoints := s.quoteJudgeEndpoints()
	if apiKey == "" || len(endpoints) == 0 {
		return model.Candidate{}, 0, "", errors.New("AI judge is not configured")
	}
	terms := make([]string, 0, len(trends))
	for _, term := range trends {
		if strings.TrimSpace(term.Term) != "" {
			terms = append(terms, term.Term)
		}
	}
	var prompt strings.Builder
	prompt.WriteString("You are the editor of a 'Today in History' Matrix stream.\n")
	prompt.WriteString("Choose at most one event to post today. Prefer genuinely surprising, self-contained, vivid events that stand on their own. Reject thin trivia, grim lists of anonymous casualties/disasters, and obvious filler. A strong match with one of today's trend terms is a bonus: prefer an uncanny real connection between the historical event and the trend, but do not force a weak event just because of a keyword match.\n")
	prompt.WriteString("If no event deserves a post today, return pick \"none\". Score standalone interest from 0 to 10; use 8+ only for genuinely compelling events.\n")
	fmt.Fprintf(&prompt, "Date: %s\n", now.Format("2006-01-02"))
	if len(terms) > 0 {
		fmt.Fprintf(&prompt, "Today's trends: %s\n", strings.Join(terms, ", "))
	} else {
		prompt.WriteString("Today's trends: unavailable\n")
	}
	prompt.WriteString("Candidates:\n")
	for _, candidate := range candidates {
		matches := candidate.Metadata["trend_matches"]
		fmt.Fprintf(&prompt, "- [%s] (%s) %s", candidate.ItemID, candidate.Metadata["year"], candidate.Metadata["event_text"])
		if matches != "" {
			fmt.Fprintf(&prompt, " [trend matches: %s]", matches)
		}
		prompt.WriteString("\n")
	}
	prompt.WriteString("Reply with JSON only: {\"pick\":\"id or none\",\"score\":0-10,\"reason\":\"short reason\"}.")
	var lastErr error
	for _, ep := range endpoints {
		payload := chatCompletionRequest{
			Model:       ep.Model,
			Temperature: 0,
			TopP:        1,
			MaxTokens:   400,
			Messages: []chatMessage{
				{Role: "system", Content: "You are a careful history editor. Return JSON only with keys pick, score, reason."},
				{Role: "user", Content: prompt.String()},
			},
		}
		var response chatCompletionResponse
		if err := s.chatCompletion(ctx, apiKey, ep.APIURL, payload, &response); err != nil {
			lastErr = err
			continue
		}
		if len(response.Choices) == 0 {
			lastErr = errors.New("judge response had no choices")
			continue
		}
		content, err := chatResponseContent(response.Choices[0].Message)
		if err != nil || strings.TrimSpace(content) == "" {
			lastErr = fmt.Errorf("judge response content error: %v", err)
			continue
		}
		decision, err := decodeHistoryDecision(content)
		if err != nil {
			lastErr = err
			continue
		}
		pick := strings.TrimPrefix(strings.TrimSpace(decision.Pick), "[")
		pick = strings.TrimSuffix(pick, "]")
		if strings.EqualFold(pick, "none") || pick == "" {
			return model.Candidate{}, decision.Score, decision.Reason, nil
		}
		for _, candidate := range candidates {
			if candidate.ItemID == pick {
				return candidate, decision.Score, decision.Reason, nil
			}
		}
		lastErr = fmt.Errorf("judge selected unknown candidate %q", decision.Pick)
	}
	return model.Candidate{}, 0, "", lastErr
}

func decodeHistoryDecision(raw string) (historyDecision, error) {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, "{"); idx >= 0 {
		raw = raw[idx:]
	}
	if idx := strings.LastIndex(raw, "}"); idx >= 0 {
		raw = raw[:idx+1]
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return historyDecision{}, err
	}
	decision := historyDecision{}
	if value, ok := payload["pick"]; ok {
		decision.Pick = strings.TrimSpace(fmt.Sprint(value))
	} else if value, ok := payload["event_id"]; ok {
		decision.Pick = strings.TrimSpace(fmt.Sprint(value))
	} else if value, ok := payload["id"]; ok {
		decision.Pick = strings.TrimSpace(fmt.Sprint(value))
	} else {
		return historyDecision{}, errors.New("judge response did not include pick")
	}
	if value, ok := payload["score"]; ok {
		switch score := value.(type) {
		case float64:
			decision.Score = score
		case string:
			fmt.Sscanf(score, "%f", &decision.Score)
		}
	}
	if value, ok := payload["reason"]; ok {
		decision.Reason = strings.TrimSpace(fmt.Sprint(value))
	}
	return decision, nil
}

func heuristicTodayInHistoryPick(candidates []model.Candidate, trends []trendsTerm) (model.Candidate, string) {
	best := model.Candidate{}
	bestMatches := 0
	for _, candidate := range candidates {
		matches := splitTrendMatches(candidate.Metadata["trend_matches"])
		if len(matches) > bestMatches {
			best = candidate
			bestMatches = len(matches)
		}
	}
	if best.ItemID != "" && bestMatches > 0 {
		return best, "heuristic trend match"
	}
	return model.Candidate{}, "no candidate qualified"
}
