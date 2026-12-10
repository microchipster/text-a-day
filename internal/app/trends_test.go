// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"textaday/internal/config"
	"textaday/internal/model"
	"textaday/internal/poster"
	"textaday/internal/selection"
	"textaday/internal/store"
)

func testTrendingService(t *testing.T, handler http.Handler) (*Service, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	st, err := store.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{
		config: config.Config{
			TrendsURL:        server.URL,
			TrendsToken:      "trends-token",
			TextADayAIAPIKey: "ai-key",
			TextADayAIModels: []string{"test-model"},
			TextADayAIURLs:   []string{server.URL},
			ManagementRoom:   "management",
		},
		store:            st,
		selector:         selection.New(1),
		poster:           poster.NewMemoryPoster(),
		quoteJudgeClient: server.Client(),
		logger:           log.New(io.Discard, "", 0),
	}, server
}

func trendingCandidates() []model.Candidate {
	return []model.Candidate{
		{ItemID: "w1", Title: "exultation", Metadata: map[string]string{"definition": "extreme joy", "difficulty": "3", "tier": "core"}},
		{ItemID: "w2", Title: "jubilee", Metadata: map[string]string{"definition": "a celebration", "difficulty": "3", "tier": "core"}},
		{ItemID: "w3", Title: "reticent", Metadata: map[string]string{"definition": "reserved", "difficulty": "3", "tier": "core"}},
	}
}

func TestPickTrendingWordCandidateUsesAISelectionAndPendsSkippedWords(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/trends":
			if r.Header.Get("Authorization") != "Bearer trends-token" {
				t.Errorf("unexpected trends auth: %q", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(trendsSnapshot{
				GeneratedAt: time.Now().UTC(),
				Terms:       []trendsTerm{{Term: "celebration", Score: 1}},
				Sources:     map[string]trendsSourceStatus{"kagi": {OK: true, Items: 1}},
			})
		case "/chat/completions":
			var request chatCompletionRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode chat request: %v", err)
			}
			if !strings.Contains(request.Messages[1].Content, `word="jubilee"`) {
				t.Errorf("prompt lacks candidate: %s", request.Messages[1].Content)
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"id\":\"w2\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}}
	choice, decision, pending, advance, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, trendingCandidates(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if choice.ItemID != "w2" || !advance {
		t.Fatalf("unexpected choice=%+v advance=%t", choice, advance)
	}
	if len(pending) != 0 {
		t.Fatalf("unexpected pending: %v", pending)
	}
	if !strings.Contains(decision.Reason, "celebration") {
		t.Fatalf("unexpected reason: %q", decision.Reason)
	}
}

func TestPickTrendingWordCandidateFallsBackWhenTrendsUnavailable(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	})
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}, Selection: model.SelectionSpec{FreshFirst: true}}
	choice, _, pending, advance, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, trendingCandidates(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if choice.ItemID != "w1" || !advance || len(pending) != 0 {
		t.Fatalf("unexpected fallback choice=%+v pending=%v advance=%t", choice, pending, advance)
	}
}

func TestPickTrendingWordCandidateRetriesEmptyAIResponse(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/trends":
			_ = json.NewEncoder(w).Encode(trendsSnapshot{
				GeneratedAt: time.Now().UTC(),
				Terms:       []trendsTerm{{Term: "celebration", Score: 1}},
				Sources:     map[string]trendsSourceStatus{"kagi": {OK: true, Items: 1}},
			})
		case "/chat/completions":
			calls++
			if calls == 1 {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":""}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"id\":\"w2\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}, Selection: model.SelectionSpec{FreshFirst: true}}
	choice, decision, _, _, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, trendingCandidates(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || choice.ItemID != "w2" || decision.Pool != "trending" {
		t.Fatalf("unexpected calls=%d choice=%+v decision=%+v", calls, choice, decision)
	}
}

func TestPickTrendingWordCandidateRejectsUnmatchedAISelection(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/trends":
			_ = json.NewEncoder(w).Encode(trendsSnapshot{
				GeneratedAt: time.Now().UTC(),
				Terms:       []trendsTerm{{Term: "celebration", Score: 1}},
				Sources:     map[string]trendsSourceStatus{"kagi": {OK: true, Items: 1}},
			})
		case "/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"id\":\"w1\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}, Selection: model.SelectionSpec{FreshFirst: true}}
	choice, decision, pending, _, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, trendingCandidates(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if choice.ItemID != "w1" || decision.Pool == "trending" || len(pending) != 0 {
		t.Fatalf("unexpected result choice=%+v decision=%+v pending=%v", choice, decision, pending)
	}
}

func TestPickTrendingWordCandidatePendsOtherRelevantCandidates(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/trends":
			_ = json.NewEncoder(w).Encode(trendsSnapshot{
				GeneratedAt: time.Now().UTC(),
				Terms:       []trendsTerm{{Term: "celebration", Score: 1}},
				Sources:     map[string]trendsSourceStatus{"kagi": {OK: true, Items: 1}},
			})
		case "/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"id\":\"w2\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	candidates := []model.Candidate{
		{ItemID: "w1", Title: "jubilee", Metadata: map[string]string{"definition": "a celebration"}},
		{ItemID: "w2", Title: "festivity", Metadata: map[string]string{"definition": "a celebration"}},
		{ItemID: "w3", Title: "reticent", Metadata: map[string]string{"definition": "reserved"}},
	}
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}, Selection: model.SelectionSpec{FreshFirst: true}}
	choice, _, pending, _, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, candidates, model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if choice.ItemID != "w2" || strings.Join(pending, ",") != "w1" {
		t.Fatalf("unexpected choice=%+v pending=%v", choice, pending)
	}
}

func TestTrendingWindowRanksMatchingCandidateFirst(t *testing.T) {
	candidates := trendingCandidates()
	svc, _ := testTrendingService(t, http.NotFoundHandler())
	window, _, _ := svc.trendingWindow(time.Now(), model.StreamSpec{ID: "word-of-the-day"}, candidates, model.StreamState{}, []trendsTerm{{Term: "celebration", Score: 1}})
	if len(window) == 0 || window[0].ItemID != "w2" {
		t.Fatalf("expected matching candidate first, got %+v", window)
	}
	if score, matches := candidateTrendMatch(window[0], []trendsTerm{{Term: "celebration", Score: 1}}); score == 0 || len(matches) == 0 {
		t.Fatal("expected a trend match")
	}
	if score, _ := candidateTrendMatch(window[0], []trendsTerm{{Term: "moon", Score: 1}}); score != 0 {
		t.Fatal("unexpected trend match")
	}
}

func TestTrendTokenMatchesPlurals(t *testing.T) {
	tokens := map[string]struct{}{"moons": {}, "attack": {}}
	for _, term := range []string{"moon", "attacks"} {
		if !trendTokenMatches(tokens, term) {
			t.Fatalf("expected %q to match", term)
		}
	}
	tokens = map[string]struct{}{"phonetic": {}}
	if trendTokenMatches(tokens, "phone") {
		t.Fatal("prefix with a different meaning must not match")
	}
}

func TestPickTrendingWordCandidateFallsBackWithoutRelevantCandidate(t *testing.T) {
	aiCalls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/trends":
			_ = json.NewEncoder(w).Encode(trendsSnapshot{
				GeneratedAt: time.Now().UTC(),
				Terms:       []trendsTerm{{Term: "moon", Score: 1}},
				Sources:     map[string]trendsSourceStatus{"kagi": {OK: true, Items: 1}},
			})
		case "/chat/completions":
			aiCalls++
			http.Error(w, "unexpected ranking request", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	})
	svc, _ := testTrendingService(t, handler)
	spec := model.StreamSpec{ID: "word-of-the-day", Source: model.SourceSpec{Kind: "vocab_csv"}, Selection: model.SelectionSpec{FreshFirst: true}}
	choice, decision, pending, advance, err := svc.pickTrendingWordCandidate(context.Background(), time.Now(), spec, trendingCandidates(), model.StreamState{})
	if err != nil {
		t.Fatal(err)
	}
	if aiCalls != 0 {
		t.Fatalf("unexpected AI calls: %d", aiCalls)
	}
	if choice.ItemID != "w1" || !advance || len(pending) != 0 || decision.Pool == "trending" {
		t.Fatalf("unexpected fallback choice=%+v decision=%+v pending=%v advance=%t", choice, decision, pending, advance)
	}
}

func TestUpdateTrendingPendingKeepsSkippedWindow(t *testing.T) {
	pending := updateTrendingPending([]string{"w1", "w2"}, trendingCandidates(), "w2")
	if strings.Join(pending, ",") != "w1,w3" {
		t.Fatalf("unexpected pending: %v", pending)
	}
}

func TestDecodeTrendingChoice(t *testing.T) {
	candidates := trendingCandidates()
	for _, raw := range []string{`{"id":"w2"}`, `{"word":"jubilee"}`, `{"id":"2"}`, `I choose w2.`} {
		choice, err := decodeTrendingChoice(raw, candidates)
		if err != nil || choice.ItemID != "w2" {
			t.Fatalf("raw=%q choice=%+v err=%v", raw, choice, err)
		}
	}
	if choice, err := decodeTrendingChoice(`{"id":""}`, candidates); err != nil || choice.ItemID != "" {
		t.Fatalf("expected no choice, got %+v err=%v", choice, err)
	}
	if _, err := decodeTrendingChoice(`{"id":"unknown"}`, candidates); err == nil {
		t.Fatal("expected unknown candidate error")
	}
}

func TestTrendsStatusSignature(t *testing.T) {
	snapshot := trendsSnapshot{Terms: []trendsTerm{{Term: "news"}}, Sources: map[string]trendsSourceStatus{
		"kagi":     {OK: true},
		"hn":       {OK: false},
		"mastodon": {OK: true},
	}}
	if got := trendsStatusSignature(snapshot, nil); got != "hn=fail,kagi=ok,mastodon=ok" {
		t.Fatalf("unexpected signature: %q", got)
	}
	if got := trendsStatusSignature(trendsSnapshot{}, context.Canceled); got != "service=down" {
		t.Fatalf("unexpected service signature: %q", got)
	}
}

func TestCandidateAfterDoesNotRewindCursor(t *testing.T) {
	candidates := trendingCandidates()
	if !candidateAfter(candidates, "", "w2") {
		t.Fatal("empty cursor should advance")
	}
	if !candidateAfter(candidates, "w1", "w2") {
		t.Fatal("later candidate should advance")
	}
	if candidateAfter(candidates, "w3", "w1") {
		t.Fatal("wrapped candidate must not rewind the cursor")
	}
}
