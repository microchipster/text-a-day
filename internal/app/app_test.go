// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"textaday/internal/config"
	"textaday/internal/model"
	"textaday/internal/poster"
)

func TestPreviewStream(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/chat/completions" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"A useful summary."}}]}`))
			return
		}
		_, _ = w.Write([]byte(`<html><body><output><id>text-a-day-001</id><title>Why the river matters</title><resume>The river is a recurring image, and the essay uses it to anchor memory.</resume><header>A small essay about attention and place.</header><content>Rivers keep moving even when we do not. The piece argues that attention is a form of stewardship.</content></output></body></html>`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModels = []string{"test-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:   "text-a-day",
		Name: "Text A Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{Name: "Text A Day"},
		Schedule: model.ScheduleSpec{
			DailyAt:  "09:00",
			Timezone: "UTC",
		},
		Source: model.SourceSpec{Kind: "text_a_day", URL: server.URL},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	result, err := service.PreviewStream(context.Background(), "text-a-day", time.Now().UTC())
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if result.Candidate.ItemID == "" || result.Candidate.Body == "" || len(result.Candidate.Messages) < 2 {
		t.Fatalf("unexpected preview result: %+v", result)
	}
	now := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)
	if _, err := service.RunStream(context.Background(), "text-a-day", now); err != nil {
		t.Fatalf("run text-a-day: %v", err)
	}
	record, ok := service.store.LastShown("text-a-day")
	if !ok {
		t.Fatal("expected text-a-day selection record")
	}
	if stored := strings.Join(record.Messages, "\n"); strings.Contains(stored, "📅 ") || strings.Contains(stored, "Text of the day:") {
		t.Fatalf("text-a-day record stored rendered or legacy content: %+v", record)
	}
}

func TestRunPostsSingleCombinedMessageAndRejectsNoNewerText(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/chat/completions" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"A useful summary."}}]}`))
			return
		}
		_, _ = w.Write([]byte(`<html><body><output><id>text-a-day-001</id><title>Why the river matters</title><resume>The river is a recurring image, and the essay uses it to anchor memory.</resume><header>A small essay about attention and place.</header><content>Rivers keep moving even when we do not. The piece argues that attention is a form of stewardship. The essay closes on the idea that care is a kind of attention.</content></output></body></html>`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModels = []string{"test-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:   "text-a-day",
		Name: "Text A Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{Name: "Text A Day"},
		Schedule: model.ScheduleSpec{
			DailyAt:  "09:00",
			Timezone: "UTC",
		},
		Source: model.SourceSpec{Kind: "text_a_day", URL: server.URL},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	now := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)
	if _, err := service.NextStream(context.Background(), "text-a-day", now); err != nil {
		t.Fatalf("next text-a-day: %v", err)
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected a single combined post, got %d posts", len(memory.Posts))
	}
	post := memory.Posts[0]
	if len(post.Messages) < 2 {
		t.Fatalf("expected post to carry all rendered sections, got %#v", post.Messages)
	}
	_, err = service.NextStream(context.Background(), "text-a-day", now.Add(time.Hour))
	if err == nil || strings.Contains(err.Error(), "no newer text") == false {
		t.Fatalf("expected no-newer-text error after the day was already posted, got: %v", err)
	}
}

func TestRunOncePostsWordOnlyOncePerDay(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	wordPath := filepath.Join(t.TempDir(), "words.csv")
	if err := os.WriteFile(wordPath, []byte("w1,sonder,awareness of other minds,The station carried a hush of strangers.\n"), 0o644); err != nil {
		t.Fatalf("write words: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "vocab_csv", Path: wordPath},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	now := time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)
	if err := service.RunOnce(context.Background(), now); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := service.RunOnce(context.Background(), now.Add(time.Minute)); err != nil {
		t.Fatalf("second run: %v", err)
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected one daily post, got %d", len(memory.Posts))
	}
}

func TestPinnedRoomIDIsPersistedAndUsed(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModels = []string{"test-model"}
	cfg.TextADayAIURLs = []string{"https://ai.example.com/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:   "text-a-day",
		Name: "Text A Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{
			RoomID: "!pinned:example.com",
			Name:   "Text A Day",
		},
		Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "text_a_day", URL: "https://example.com"},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	roomID, err := service.EnsureRoom(context.Background(), service.ConfiguredStreams()[0])
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!pinned:example.com" {
		t.Fatalf("unexpected room id %q", roomID)
	}
	if stored, ok := service.store.Room("text-a-day"); !ok || stored.RoomID != "!pinned:example.com" {
		t.Fatalf("pinned room not persisted: %+v, ok=%v", stored, ok)
	}
}

func TestRunStreamFailsWhenAllQuotesAreRejected(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	quotePath := filepath.Join(t.TempDir(), "quotes.csv")
	if err := os.WriteFile(quotePath, []byte("id,quote,author\nq1,\"A bad quote.\",\"Bad Author\"\n"), 0o644); err != nil {
		t.Fatalf("write quote corpus: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"approve\":false,\"reason\":\"too generic\"}"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.QuoteAIAPIKey = "quote-key"
	cfg.QuoteAIModels = []string{"test-model", "fallback-model"}
	cfg.QuoteAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:   "quote-of-the-day",
		Name: "Quote of the Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{Name: "Quote of the Day"},
		Schedule: model.ScheduleSpec{
			DailyAt:  "09:15",
			Timezone: "UTC",
		},
		Source: model.SourceSpec{Kind: "quote_text", Path: quotePath},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if err := service.store.RecordSelection(model.SelectionRecord{StreamID: "quote-of-the-day", ItemID: "old-1", SourceID: "legacy", Title: "Old Author", Body: "An older quote.", Status: "shown", Reason: "seed", SelectedAt: time.Now().Add(-48 * time.Hour), ShownAt: time.Now().Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("seed fallback selection: %v", err)
	}
	now := time.Date(2026, 8, 12, 9, 15, 0, 0, time.UTC)
	if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now); err == nil || !strings.Contains(err.Error(), "all quote candidates were rejected") {
		t.Fatalf("expected clear quote rejection error, got %v", err)
	}
	if len(memory.Posts) != 0 {
		t.Fatalf("expected no post after quote rejection, got %d", len(memory.Posts))
	}
	if !service.store.NeverShow("q1") {
		t.Fatalf("expected rejected quote to be marked never-show")
	}
}

func TestRunStreamFailsWhenQuoteJudgeIsUnavailable(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	quotePath := filepath.Join(t.TempDir(), "quotes.csv")
	if err := os.WriteFile(quotePath, []byte("id,quote,author\nq1,\"A fine quote.\",\"Good Author\"\n"), 0o644); err != nil {
		t.Fatalf("write quote corpus: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/chat/completions":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.QuoteAIAPIKey = "quote-key"
	cfg.QuoteAIModels = []string{"test-model", "fallback-model"}
	cfg.QuoteAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:   "quote-of-the-day",
		Name: "Quote of the Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{Name: "Quote of the Day"},
		Schedule: model.ScheduleSpec{
			DailyAt:  "09:15",
			Timezone: "UTC",
		},
		Source: model.SourceSpec{Kind: "quote_text", Path: quotePath},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	now := time.Date(2026, 8, 12, 9, 15, 0, 0, time.UTC)
	if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now); err == nil || !strings.Contains(err.Error(), "judge quote") {
		t.Fatalf("expected clear judge error, got %v", err)
	}
	if len(memory.Posts) != 0 {
		t.Fatalf("expected no post after judge failure, got %d", len(memory.Posts))
	}
	if service.store.NeverShow("q1") {
		t.Fatalf("did not expect judge outage to mark quote never-show")
	}
}

func TestPreviewStreamKeepsCorpusSentenceWithoutAI(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	rhymePath := filepath.Join(dir, "rhymes.json")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,The train carried a hush of strangers.\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{"sonder":{"definition":"awareness of other minds","etymology":"from modern English","synonyms":["empathy","awareness"],"antonyms":["insularity"],"examples":["The poem captured sonder."],"translations":["French: conscience"]}}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	if err := os.WriteFile(rhymePath, []byte(`{"sonder":["ponder","wander"]}`), 0o644); err != nil {
		t.Fatalf("write rhymes: %v", err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"Sonder drifted through the station like a secret constellation."}`}}},
		})
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "summary-key"
	cfg.TextADayAIModels = []string{"summary-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath, RhymePath: rhymePath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	result, err := service.PreviewStream(context.Background(), "word-of-the-day", time.Now().UTC())
	if err != nil {
		t.Fatalf("preview stream: %v", err)
	}
	if requests != 0 {
		t.Fatalf("got %d AI requests, want none with a deterministic corpus sentence", requests)
	}
	if got := result.Candidate.Metadata["sentence"]; got != "The train carried a hush of strangers." {
		t.Fatalf("deterministic corpus sentence was not preserved %q", got)
	}
	if _, ok := result.Candidate.Metadata["sentence_original"]; ok {
		t.Fatalf("deterministic sentence should not carry sentence_original: %+v", result.Candidate.Metadata)
	}
	if !strings.Contains(result.Candidate.Body, "an awareness of the lives of others") || !strings.Contains(result.Candidate.Body, "The train carried a hush of strangers.") {
		t.Fatalf("unexpected body: %q", result.Candidate.Body)
	}
}

func TestPreviewStreamBoostsWordSentenceWithoutCorpusSentence(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	rhymePath := filepath.Join(dir, "rhymes.json")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{"sonder":{"definition":"awareness of other minds","etymology":"from modern English","synonyms":["empathy","awareness"],"antonyms":["insularity"],"translations":["French: conscience"]}}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	if err := os.WriteFile(rhymePath, []byte(`{"sonder":["ponder","wander"]}`), 0o644); err != nil {
		t.Fatalf("write rhymes: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if req.Model != "summary-model" {
			t.Fatalf("unexpected model %q", req.Model)
		}
		if len(req.Messages) < 2 || !strings.Contains(req.Messages[1].Content, "definition: awareness of other minds") || !strings.Contains(req.Messages[1].Content, "rhymes: ponder, wander") {
			t.Fatalf("prompt did not include enrichment clues: %#v", req.Messages)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"Sonder drifted through the station like a secret constellation."}`}}},
		})
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "summary-key"
	cfg.TextADayAIModels = []string{"summary-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath, RhymePath: rhymePath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	result, err := service.PreviewStream(context.Background(), "word-of-the-day", time.Now().UTC())
	if err != nil {
		t.Fatalf("preview stream: %v", err)
	}
	if got := result.Candidate.Metadata["sentence"]; got != "Sonder drifted through the station like a secret constellation." {
		t.Fatalf("unexpected boosted sentence %q", got)
	}
	if !strings.Contains(result.Candidate.Body, "an awareness of the lives of others") || !strings.Contains(result.Candidate.Body, "Sonder drifted through the station like a secret constellation.") {
		t.Fatalf("unexpected boosted body: %q", result.Candidate.Body)
	}
}

func TestRunStreamFailsWhenWordBoostIsUnavailable(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/chat/completions" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "summary-key"
	cfg.TextADayAIModels = []string{"summary-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	var logs bytes.Buffer
	service, err := New(context.Background(), configPath, log.New(&logs, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], time.Now().UTC()); err == nil || !strings.Contains(err.Error(), "word sentence boost") {
		t.Fatalf("expected clear word boost error, got %v", err)
	}
	if len(memory.Posts) != 0 {
		t.Fatalf("expected no post after word boost failure, got %d", len(memory.Posts))
	}
	if !strings.Contains(logs.String(), "word sentence boost request failed") || !strings.Contains(logs.String(), "failed after 3 attempts") {
		t.Fatalf("missing word boost diagnostics: %s", logs.String())
	}
}

func TestWordBoostRetriesEmptyResponse(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	corpusPath := filepath.Join(t.TempDir(), "words.csv")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		requests++
		if requests == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"Sonder gathered in the quiet between passing trains."}`}}},
		})
	}))
	defer server.Close()

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "summary-key"
	cfg.TextADayAIModels = []string{"summary-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	var logs bytes.Buffer
	service, err := New(context.Background(), configPath, log.New(&logs, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	result, err := service.PreviewStream(context.Background(), "word-of-the-day", time.Now().UTC())
	if err != nil {
		t.Fatalf("preview stream: %v", err)
	}
	if requests != 2 {
		t.Fatalf("got %d AI requests, want retry after empty response", requests)
	}
	if got := result.Candidate.Metadata["sentence"]; got != "Sonder gathered in the quiet between passing trains." {
		t.Fatalf("unexpected retried sentence: %q", got)
	}
	if !strings.Contains(logs.String(), "word sentence boost response empty") {
		t.Fatalf("missing empty response diagnostic: %s", logs.String())
	}
}

func TestWordBoostEmptyResponseIsHardLoggedError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{}})
	}))
	defer server.Close()

	var logs bytes.Buffer
	service := &Service{
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}
	_, err := service.requestWordSentence(context.Background(), "key", server.URL+"/api/v1", "model", "word: sonder")
	if err == nil || !strings.Contains(err.Error(), "AI response did not include choices") {
		t.Fatalf("expected hard empty-response error, got %v", err)
	}
	if requests != wordBoostMaxAttempts {
		t.Fatalf("got %d requests, want %d", requests, wordBoostMaxAttempts)
	}
	output := logs.String()
	for _, message := range []string{"word sentence boost response empty", "word sentence boost hard failure", "AI response did not include choices"} {
		if !strings.Contains(output, message) {
			t.Fatalf("missing %q in logs: %s", message, output)
		}
	}
}

func TestWordBoostEmptyJSONSentenceIsHardError(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"sentence\":\"\"}"}}]}`)
	}))
	defer server.Close()

	var logs bytes.Buffer
	service := &Service{
		config:           config.Config{TextADayAIAPIKey: "test-key"},
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}

	_, err := service.requestWordSentence(context.Background(), "test-key", server.URL, "test-model", "make a sentence")
	if err == nil || !strings.Contains(err.Error(), "non-empty sentence") {
		t.Fatalf("requestWordSentence() error = %v, want empty JSON sentence error", err)
	}
	if got := requests.Load(); got != wordBoostMaxAttempts {
		t.Fatalf("got %d requests, want %d", got, wordBoostMaxAttempts)
	}
	if !strings.Contains(logs.String(), "word sentence boost response invalid") || !strings.Contains(logs.String(), "word sentence boost hard failure") {
		t.Fatalf("logs do not describe empty JSON response: %s", logs.String())
	}
}

func TestWordBoostReasoningContentIsNeverUsedAsSentence(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"","reasoning":"We need to output JSON only. The word is 14 july but actually it's Bastille Day."}}]}`)
	}))
	defer server.Close()

	var logs bytes.Buffer
	service := &Service{
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}
	_, err := service.requestWordSentence(context.Background(), "test-key", server.URL, "test-model", "make a sentence")
	if err == nil {
		t.Fatal("expected hard error when only reasoning is returned")
	}
	if got := requests.Load(); got != wordBoostMaxAttempts {
		t.Fatalf("got %d requests, want %d", got, wordBoostMaxAttempts)
	}
	output := logs.String()
	if strings.Contains(output, "Bastille Day") {
		t.Fatalf("chain-of-thought reasoning leaked into logs: %s", output)
	}
	if !strings.Contains(output, "AI response was empty") {
		t.Fatalf("expected empty-response diagnostic, got: %s", output)
	}
}

func TestRunStreamPostsFormattedWordWithHeaderInFirstMessage(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	rhymePath := filepath.Join(dir, "rhymes.json")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,The train carried a hush of strangers.\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{"sonder":{"definition":"awareness of other minds","etymology":"from modern English","synonyms":["empathy","awareness"],"antonyms":["insularity"],"examples":["The poem captured sonder."],"translations":["French: conscience"]}}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	if err := os.WriteFile(rhymePath, []byte(`{"sonder":["ponder","wander"]}`), 0o644); err != nil {
		t.Fatalf("write rhymes: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"sentence\":\"Sonder drifted through the station like a secret constellation.\"}"}}]}`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "summary-key"
	cfg.TextADayAIModels = []string{"summary-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath, RhymePath: rhymePath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	now := time.Date(2026, 8, 11, 9, 30, 0, 0, time.UTC)
	if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now); err != nil {
		t.Fatalf("run stream: %v", err)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected one post, got %d", len(memory.Posts))
	}
	posted := strings.Join(memory.Posts[0].Messages, "\n\n")
	for _, want := range []string{
		"📅 Tuesday · 11 August 2026",
		boldWordTitle("sonder"),
		"📖 awareness of other minds",
		"💬 The train carried a hush of strangers.",
		"➕ empathy, awareness\n➖ insularity",
		"🎵 ponder, wander",
	} {
		if !strings.Contains(posted, want) {
			t.Fatalf("formatted Matrix content missing %q:\n%s", want, posted)
		}
	}
	for _, unwanted := range []string{"**", "━━", `{"definition"`} {
		if strings.Contains(posted, unwanted) {
			t.Fatalf("formatted Matrix content retained %q:\n%s", unwanted, posted)
		}
	}
	if strings.HasPrefix(memory.Posts[0].Messages[0], "📅 ") == false {
		t.Fatalf("daily header was not attached to first message: %#v", memory.Posts[0].Messages)
	}
	record, ok := service.store.LastShown("word-of-the-day")
	if !ok {
		t.Fatal("expected raw selection record")
	}
	if strings.Contains(record.Body, "📖") || strings.Contains(strings.Join(record.Messages, "\n"), "📅 ") {
		t.Fatalf("selection record stored rendered content: %+v", record)
	}
	if _, err := service.RepeatStream(context.Background(), "word-of-the-day", now.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("repeat stream: %v", err)
	}
	if len(memory.Posts) != 2 {
		t.Fatalf("expected repeated post, got %d", len(memory.Posts))
	}
	repeated := strings.Join(memory.Posts[1].Messages, "\n\n")
	if !strings.Contains(repeated, "📅 Wednesday · 12 August 2026") || !strings.Contains(repeated, "📖 awareness of other minds") {
		t.Fatalf("repeat did not render current content: %s", repeated)
	}
	if strings.Contains(repeated, "No fresh content was available") {
		t.Fatalf("repeat replayed fallback warning: %s", repeated)
	}
}

func TestFormatWordBodyRendersRichDictionaryEntry(t *testing.T) {
	body := formatWordBody(model.Candidate{
		Title: "ameliorate",
		Body:  "to make something better\n\nGood habits can ameliorate a rough day.",
		Metadata: map[string]string{
			"meaning":          "to make something better",
			"sentence":         "Good habits can ameliorate a rough day.",
			"definition":       "to improve something harmful or unsatisfactory",
			"definition_types": "v",
			"pronunciation":    "IY1 L IY0 E R EY2 T",
			"etymology":        "from Latin melior, better",
			"synonyms":         "improve, enhance, better",
			"antonyms":         "worsen, impair",
			"examples":         "The new policy ameliorated the burden.",
			"translations":     "French: ameliorer",
			"rhymes":           "celebrate, create, elevate, relate, nominate, ornate, imitate, vibrate, extra-rhyme",
		},
	})
	for _, want := range []string{
		"🔊 /ˈiːliːərˌeɪt/",
		"📖 verb: to improve something harmful or unsatisfactory",
		"🧬 from Latin melior, better",
		"💬 Good habits can ameliorate a rough day.",
		"➕ improve, enhance, better\n➖ worsen, impair",
		"🎵 celebrate, create, elevate, relate, nominate, ornate, imitate, vibrate",
		"🌐 French: ameliorer",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rich word body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "extra-rhyme") {
		t.Fatalf("rhymes were not capped:\n%s", body)
	}
}

func TestFormatWordBodyNumbersMultipleDefinitions(t *testing.T) {
	body := formatWordBody(model.Candidate{Metadata: map[string]string{
		"definition":       "get better; to make better; improve a condition",
		"definition_types": "v; v; v",
	}})
	if body != "📖 verb: get better; to make better; improve a condition" {
		t.Fatalf("same-part-of-speech definitions were not collapsed:\n%s", body)
	}
}

func TestFormatWordBodyNumbersMixedDefinitions(t *testing.T) {
	body := formatWordBody(model.Candidate{Metadata: map[string]string{
		"definition":       "get better; improvement",
		"definition_types": "v; n",
	}})
	if body != "📖 Definitions:\n1. verb: get better\n2. noun: improvement" {
		t.Fatalf("mixed definitions were not numbered:\n%s", body)
	}
}

func TestFormatPronunciationPreservesFormattedValue(t *testing.T) {
	for _, pronunciation := range []string{"/ˈmelɪəreɪt/", `\\A*mel"io*rate\\`} {
		if got := formatPronunciation(pronunciation); got != pronunciation {
			t.Fatalf("formatPronunciation(%q) = %q", pronunciation, got)
		}
	}
}

func TestFormatWordBodyKeepsSingleDefinitionOnOneLine(t *testing.T) {
	body := formatWordBody(model.Candidate{Metadata: map[string]string{
		"definition":       "happy accident",
		"definition_types": "n",
	}})
	if strings.Contains(body, "\n") || body != "📖 noun: happy accident" {
		t.Fatalf("single definition was not kept on one line:\n%s", body)
	}
}

func TestFormatWordBodyOmitsMissingThesaurusAndRhymes(t *testing.T) {
	body := formatWordBody(model.Candidate{
		Title:    "lacuna",
		Body:     "a gap or missing part",
		Metadata: map[string]string{"meaning": "a gap or missing part"},
	})
	for _, unwanted := range []string{"🔁", "🎵", "none listed", "none found"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("empty word metadata rendered %q:\n%s", unwanted, body)
		}
	}
}

func TestCandidateFromRecordRebuildsLegacyWordContent(t *testing.T) {
	candidate := candidateFromRecord(model.StreamSpec{Source: model.SourceSpec{Kind: "vocab_csv"}}, model.SelectionRecord{
		Title:    "🔤 𝗮𝗺𝗲𝗹𝗶𝗼𝗿𝗮𝘁𝗲",
		Body:     "📖\nold rendered definition",
		Messages: []string{"No fresh content was available", "📅 Wednesday · 12 August 2026\n\nold rendered content"},
		Metadata: map[string]string{
			"word":     "ameliorate",
			"meaning":  "to make better",
			"sentence": "The policy ameliorated the burden.",
		},
	})
	if candidate.Title != "ameliorate" || candidate.Body != "to make better\n\nThe policy ameliorated the burden." {
		t.Fatalf("legacy record was not restored to raw content: %+v", candidate)
	}
	if len(candidate.Messages) != 0 || candidate.Metadata["fallback_warning"] != "" {
		t.Fatalf("legacy rendered messages survived replay restoration: %+v", candidate)
	}
}

func TestRepeatWordRefreshesDictionaryMetadata(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	rhymePath := filepath.Join(dir, "rhymes.json")
	if err := os.WriteFile(corpusPath, []byte("1,ameliorate,to make better,Good habits ameliorate rough days.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{"ameliorate":{"definition":"to improve something harmful or unsatisfactory","synonyms":["improve","better"],"antonyms":["worsen"],"rhymes":["accelerate","celebrate"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rhymePath, []byte(`{"ameliorate":["accelerate","celebrate"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:        "word-of-the-day",
		Name:      "Word of the Day",
		Kind:      model.StreamKindPublic,
		Room:      model.RoomSpec{Name: "Word of the Day"},
		Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath, RhymePath: rhymePath},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatal(err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.RecordSelection(model.SelectionRecord{
		StreamID: "word-of-the-day",
		ItemID:   "1",
		Title:    "ameliorate",
		Body:     "to make better\n\nGood habits ameliorate rough days.",
		Status:   "shown",
		Metadata: map[string]string{"word": "ameliorate", "meaning": "to make better", "sentence": "Good habits ameliorate rough days."},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RepeatStream(context.Background(), "word-of-the-day", time.Date(2026, 8, 12, 9, 30, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok || len(memory.Posts) != 1 {
		t.Fatalf("unexpected repeat posts: %#v", memory)
	}
	posted := strings.Join(memory.Posts[0].Messages, "\n\n")
	for _, want := range []string{"➕ improve, better\n➖ worsen", "🎵 accelerate, celebrate"} {
		if !strings.Contains(posted, want) {
			t.Fatalf("repeat did not refresh dictionary metadata %q:\n%s", want, posted)
		}
	}
}

func TestWordSourceFailsForHostOnlyDataPaths(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dataDir := t.TempDir()
	corpusPath := filepath.Join(t.TempDir(), "words.csv")
	if err := os.WriteFile(corpusPath, []byte("1,ameliorate,to make better,Good habits ameliorate rough days.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "dictionary.json"), []byte(`{
  "ameliorate":{"definition":"to improve something harmful or unsatisfactory","synonyms":["improve","better"],"antonyms":["worsen"]},
  "luminous":{"definition":"full of light"},
  "wistful":{"definition":"showing gentle sadness"}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "rhymes.json"), []byte(`{"ameliorate":["accelerate","celebrate"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source: model.SourceSpec{
			Kind:           "vocab_csv",
			Path:           corpusPath,
			DictionaryPath: "/matrix/text-a-day/data/dictionary.json",
			RhymePath:      "/matrix/text-a-day/data/rhymes.json",
		},
		Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 3},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatal(err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	source, err := service.sourceFor(service.ConfiguredStreams()[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.Candidates(context.Background(), model.StreamState{}); err == nil || !strings.Contains(err.Error(), "dictionary") {
		t.Fatalf("expected configured host-only path error, got %v", err)
	}
}

func TestRepeatTextADayReformatsLegacyMessages(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "text-a-day",
		Name:     "Text A Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Text A Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "text_a_day", URL: "https://example.com"},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	if err := service.store.RecordSelection(model.SelectionRecord{
		StreamID: "text-a-day",
		ItemID:   "text-a-day-001",
		Title:    "Example Title",
		Body:     "Text of the day:\n\n-------- Details --------\n\nAlice",
		Messages: []string{
			"📅 Monday · 10 August 2026\n\nText of the day:\n\n-------- Details --------\n\nAlice",
			"-------- Content --------\n\nA useful passage.",
		},
		Status: "shown",
	}); err != nil {
		t.Fatalf("record legacy selection: %v", err)
	}
	if _, err := service.RepeatStream(context.Background(), "text-a-day", time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("repeat text-a-day: %v", err)
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 1 || len(memory.Posts[0].Messages) < 2 {
		t.Fatalf("unexpected repeated messages: %#v", memory.Posts)
	}
	first := memory.Posts[0].Messages[0]
	if !strings.HasPrefix(first, "📅 Wednesday · 12 August 2026") {
		t.Fatalf("current date header missing from Details: %q", first)
	}
	if strings.Contains(first, "Text of the day:") {
		t.Fatalf("legacy Text of the day prefix survived repeat: %q", first)
	}
	if !strings.Contains(first, "Details") {
		t.Fatalf("Details missing after repeat: %q", first)
	}
}

func TestRunStreamUsesDictionaryWordsAfterSeedCorpus(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	if err := os.WriteFile(corpusPath, []byte("1,serendipity,a happy accident,The discovery felt like serendipity.\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{
  "ephemeral":{"definition":"lasting for a short time"},
  "luminous":{"definition":"full of or giving off light"},
  "wistful":{"definition":"showing a vague or regretful longing"}
}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath},
		Selection: model.SelectionSpec{
			FreshFirst:      true,
			RepeatDelayDays: 3650,
			MaxCandidates:   4,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	for day := 0; day < 4; day++ {
		now := time.Date(2026, 8, 11+day, 9, 30, 0, 0, time.UTC)
		if _, err := service.RunDue(context.Background(), now); err != nil {
			t.Fatalf("run %d: %v", day+1, err)
		}
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 4 {
		t.Fatalf("expected four fresh posts, got %d", len(memory.Posts))
	}
	seen := make(map[string]struct{}, len(memory.Posts))
	for _, post := range memory.Posts {
		if strings.Contains(strings.Join(post.Messages, "\n\n"), "No fresh content was available") {
			t.Fatalf("unexpected stale-content warning: %+v", post.Messages)
		}
		if _, duplicate := seen[post.ItemID]; duplicate {
			t.Fatalf("repeated candidate before source exhausted: %q", post.ItemID)
		}
		seen[post.ItemID] = struct{}{}
	}
	expectedItemIDs := map[string]struct{}{
		"1":                    {},
		"dictionary:ephemeral": {},
		"dictionary:luminous":  {},
		"dictionary:wistful":   {},
	}
	for _, post := range memory.Posts {
		if _, ok := expectedItemIDs[post.ItemID]; !ok {
			t.Fatalf("unexpected item ID posted: %q", post.ItemID)
		}
	}
}

func TestCorpusSourceLoadsBeyondOldMaxCandidatesLimit(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	var builder strings.Builder
	for i := 0; i < 200; i++ {
		first := string(rune('a' + (i % 26)))
		second := string(rune('a' + ((i / 26) % 26)))
		third := string(rune('a' + ((i / (26 * 26)) % 26)))
		word := first + second + third + "word"
		builder.WriteString(fmt.Sprintf("%d,%s,meaning of %s,example sentence\n", i+1, word, word))
	}
	if err := os.WriteFile(corpusPath, []byte(builder.String()), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "vocab_csv", Path: corpusPath},
		Selection: model.SelectionSpec{
			FreshFirst:      true,
			RepeatDelayDays: 3650,
			MaxCandidates:   128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	source, err := service.sourceFor(service.ConfiguredStreams()[0])
	if err != nil {
		t.Fatalf("source for: %v", err)
	}
	candidates, _, err := source.Candidates(context.Background(), model.StreamState{})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 200 {
		t.Fatalf("expected all 200 candidates to be loaded without arbitrary 128 truncation, got %d", len(candidates))
	}
}

func TestNextStreamWordOfTheDayNeverPicksNumericOrRomanWords(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	if err := os.WriteFile(corpusPath, []byte("1,140th,ordinal,The 140th item.\n2,1st,first,The first item.\n3,11-plus,exam,The 11-plus examination.\n4,2 chronicles,book,Genealogies.\n5,hundred-and-sixty-fifth,ordinal,The one hundred sixty fifth item.\n6,ox,plural,The oxen.\n7,to,preposition,To be.\n8,lucid,clear,A lucid mind.\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{
  "0":{"definition":"zero"},
  "1":{"definition":"one"},
  "105":{"definition":"one hundred five"},
  "II Chronicles":{"definition":"second book of chronicles"},
  "IV":{"definition":"four"},
  "hundred-and-sixty-fifth":{"definition":"the ordinal number of one hundred sixty five in counting order"},
  "resplendent":{"definition":"attractive and impressive through being richly colorful"}
}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath},
		Selection: model.SelectionSpec{
			FreshFirst:      true,
			RepeatDelayDays: 3650,
			MaxCandidates:   128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	now := time.Date(2026, 8, 20, 9, 30, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		_, err := service.NextStream(context.Background(), "word-of-the-day", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("next stream %d: %v", i+1, err)
		}
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(memory.Posts))
	}
	for _, post := range memory.Posts {
		for _, bad := range []string{"140th", "1st", "11-plus", "2 chronicles", "II Chronicles", " 1 ", "105", " 0 ", "hundred-and-sixty-fifth", " ox ", " to "} {
			if strings.Contains(post.Title, bad) || strings.Contains(post.ItemID, bad) {
				t.Fatalf("unexpected numeric/roman word selected: post title=%q itemId=%q", post.Title, post.ItemID)
			}
		}
	}
}

func TestNextStreamWordOfTheDayNeverPicksProperNounsOrMultiWords(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	dictionaryPath := filepath.Join(dir, "dictionary.json")
	if err := os.WriteFile(corpusPath, []byte("1,max weber,sociologist,German sociologist (1864-1920)\n2,current of air,wind,a flow of air\n3,aachen,city,a city in western Germany near the border\n4,foehn,wind,a warm dry wind down the Alps\n"), 0o644); err != nil {
		t.Fatalf("write corpus: %v", err)
	}
	if err := os.WriteFile(dictionaryPath, []byte(`{
  "max weber":{"definition":"German sociologist and pioneer of sociology (1864-1920)"},
  "current of air":{"definition":"a current of air that moves"},
  "aalto":{"definition":"Finnish architect and designer (1898-1976)"},
  "mellifluous":{"definition":"sweet or musical; pleasant to hear"}
}`), 0o644); err != nil {
		t.Fatalf("write dictionary: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:       "word-of-the-day",
		Name:     "Word of the Day",
		Kind:     model.StreamKindPublic,
		Room:     model.RoomSpec{Name: "Word of the Day"},
		Schedule: model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "vocab_csv", Path: corpusPath, DictionaryPath: dictionaryPath},
		Selection: model.SelectionSpec{
			FreshFirst:      true,
			RepeatDelayDays: 3650,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	now := time.Date(2026, 8, 22, 9, 30, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		_, err := service.NextStream(context.Background(), "word-of-the-day", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("next stream %d: %v", i+1, err)
		}
	}
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if len(memory.Posts) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(memory.Posts))
	}
	for _, post := range memory.Posts {
		for _, bad := range []string{"max weber", "current of air", "aachen", "aalto"} {
			if strings.EqualFold(post.Title, bad) || strings.Contains(post.ItemID, bad) {
				t.Fatalf("unexpected proper noun or multi-word selected: post title=%q itemId=%q", post.Title, post.ItemID)
			}
		}
	}
}

func TestFormatDMCommandSetsPrivateWordHistogram(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	dir := t.TempDir()
	histogramPath := filepath.Join(dir, "histogram.csv")
	if err := os.WriteFile(histogramPath, []byte("word,count\nrare,1\ncommon,100\n"), 0o644); err != nil {
		t.Fatalf("write histogram: %v", err)
	}
	roomID := "!dm-room:example.com"
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:        "private-word",
		Name:      "Private Word",
		Kind:      model.StreamKindPrivate,
		Room:      model.RoomSpec{RoomID: roomID, Name: "Private Word"},
		Schedule:  model.ScheduleSpec{DailyAt: "10:00", Timezone: "UTC"},
		Source:    model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join(dir, "words.csv")},
		Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 128},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	if err := service.store.SetDMRoom(model.DMRoomState{UserID: "@alice:example.com", RoomID: roomID, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("set dm room: %v", err)
	}
	result, err := service.FormatDMCommand(context.Background(), "@alice:example.com", "histogram "+histogramPath)
	if err != nil {
		t.Fatalf("format dm command: %v", err)
	}
	if !strings.Contains(result, "set histogram for private-word") {
		t.Fatalf("unexpected command result: %q", result)
	}
	updated, ok := service.ConfiguredStream("private-word")
	if !ok {
		t.Fatal("missing updated stream")
	}
	if updated.Source.HistogramPath != histogramPath {
		t.Fatalf("unexpected histogram path %q", updated.Source.HistogramPath)
	}
}

func TestServiceHealthCheck(t *testing.T) {
	t.Run("verifies text-a-day and quote judge when configured", func(t *testing.T) {
		textRequests := 0
		quoteRequests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["model"] == "text-model" {
				textRequests++
			} else if body["model"] == "quote-model" {
				quoteRequests++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
			})
		}))
		defer server.Close()

		configPath := filepath.Join(t.TempDir(), "textaday.json")
		cfg := config.Default()
		cfg.DataDir = t.TempDir()
		cfg.TextADayAIAPIKey = "text-key"
		cfg.TextADayAIModels = []string{"text-model"}
		cfg.TextADayAIURLs = []string{server.URL}
		cfg.QuoteAIAPIKey = "quote-key"
		cfg.QuoteAIModels = []string{"quote-model"}
		cfg.QuoteAIURLs = []string{server.URL}
		cfg.Streams = []model.StreamSpec{
			{
				ID:        "text-stream",
				Kind:      model.StreamKindPublic,
				Room:      model.RoomSpec{Name: "Text Stream"},
				Source:    model.SourceSpec{Kind: "text_a_day", URL: server.URL},
				Schedule:  model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
				Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 10},
			},
			{
				ID:        "quote-stream",
				Kind:      model.StreamKindPublic,
				Room:      model.RoomSpec{Name: "Quote Stream"},
				Source:    model.SourceSpec{Kind: "quote_text", Path: "/dev/null"},
				Schedule:  model.ScheduleSpec{DailyAt: "09:15", Timezone: "UTC"},
				Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 10},
			},
		}
		if err := cfg.Save(configPath); err != nil {
			t.Fatalf("save config: %v", err)
		}
		var logs bytes.Buffer
		service, err := New(context.Background(), configPath, log.New(&logs, "", 0))
		if err != nil {
			t.Fatalf("new service: %v", err)
		}
		service.quoteJudgeClient = server.Client()

		if err := service.HealthCheck(context.Background()); err != nil {
			t.Fatalf("HealthCheck() unexpected error: %v", err)
		}
		if textRequests == 0 || quoteRequests == 0 {
			t.Fatalf("expected both health checks to execute: text=%d, quote=%d", textRequests, quoteRequests)
		}
		if !strings.Contains(logs.String(), "AI health check passed") {
			t.Fatalf("missing health check pass log: %s", logs.String())
		}
	})

	t.Run("fails when text-a-day health check fails", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "server error", http.StatusInternalServerError)
		}))
		defer server.Close()

		configPath := filepath.Join(t.TempDir(), "textaday.json")
		cfg := config.Default()
		cfg.DataDir = t.TempDir()
		cfg.TextADayAIAPIKey = "text-key"
		cfg.TextADayAIModels = []string{"text-model"}
		cfg.TextADayAIURLs = []string{server.URL}
		cfg.Streams = []model.StreamSpec{
			{
				ID:        "text-stream",
				Kind:      model.StreamKindPublic,
				Room:      model.RoomSpec{Name: "Text Stream"},
				Source:    model.SourceSpec{Kind: "text_a_day", URL: server.URL},
				Schedule:  model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
				Selection: model.SelectionSpec{FreshFirst: true, MaxCandidates: 10},
			},
		}
		if err := cfg.Save(configPath); err != nil {
			t.Fatalf("save config: %v", err)
		}
		var logs bytes.Buffer
		service, err := New(context.Background(), configPath, log.New(&logs, "", 0))
		if err != nil {
			t.Fatalf("new service: %v", err)
		}

		if err := service.HealthCheck(context.Background()); err == nil {
			t.Fatal("HealthCheck() expected error when backend fails, got nil")
		}
		if !strings.Contains(logs.String(), "Text A Day AI health check failed") {
			t.Fatalf("missing failure log: %s", logs.String())
		}
	})
}

func TestDecodeWordBoostExtractsPronunciationAndRhymes(t *testing.T) {
	for _, raw := range []string{
		`{"sentence":"A dry wind called the foehn swept the valley.","pronunciation":"/feɪn/","rhymes":["drain","gain","lane","main","rain","vein"]}`,
		`{"sentence":"A dry wind called the foehn swept the valley.","pronunciation":"feɪn","rhymes":"drain, gain, lane, main, rain, vein"}`,
	} {
		result, err := decodeWordBoost(raw)
		if err != nil {
			t.Fatalf("decodeWordBoost(%q): %v", raw, err)
		}
		if got := result.Sentence; !strings.Contains(got, "foehn") {
			t.Fatalf("unexpected sentence %q", got)
		}
		if got := result.Pronunciation; got != "/feɪn/" {
			t.Fatalf("unexpected pronunciation %q", got)
		}
		joined := strings.Join(result.Rhymes, ", ")
		for _, want := range []string{"drain", "rain", "vein"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("rhymes missing %q: %q", want, joined)
			}
		}
		if strings.Contains(joined, "enz") {
			t.Fatalf("unexpected rhyme content: %q", joined)
		}
	}
}

func TestDecodeWordBoostDropsJunkRhymesAndPronunciation(t *testing.T) {
	result, err := decodeWordBoost(`{"sentence":"The foehn arrives without a warning.","pronunciation":"not a pronunciation at all 100","rhymes":["drain","7th","i","xx1","rain","1st","stay","prey","they","grey"]}`)
	if err != nil {
		t.Fatalf("decodeWordBoost: %v", err)
	}
	if result.Pronunciation != "" {
		t.Fatalf("nonsense pronunciation kept: %q", result.Pronunciation)
	}
	for _, word := range []string{"7th", "i", "xx1", "1st"} {
		if slices.Contains(result.Rhymes, word) {
			t.Fatalf("junk rhyme kept: %q in %v", word, result.Rhymes)
		}
	}
	if len(result.Rhymes) > 8 {
		t.Fatalf("rhymes exceeded cap: %q", result.Rhymes)
	}
}

func TestBoostWordCandidateFillsPronunciationAndRhymesGaps(t *testing.T) {
	var received atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store(true)
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"The warm foehn chased the snow away.","pronunciation":"/feɪn/","rhymes":["drain","rain","7th","main","1st","vein"]}`}}},
		})
	}))
	defer server.Close()

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "boost-key"
	cfg.TextADayAIModels = []string{"boost-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	var logs bytes.Buffer
	service := &Service{
		config:           cfg,
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}
	choice := model.Candidate{
		Title:    "foehn",
		Body:     "a warm dry wind",
		Metadata: map[string]string{"meaning": "a warm dry wind"},
	}
	boosted, changed, err := service.boostWordCandidate(context.Background(), model.StreamSpec{Source: model.SourceSpec{Kind: "vocab_csv"}}, choice)
	if err != nil {
		t.Fatalf("boostWordCandidate: %v", err)
	}
	if !changed {
		t.Fatal("expected the word candidate to be boosted")
	}
	if !received.Load() {
		t.Fatal("expected AI request to be made")
	}
	if got := boosted.Metadata["pronunciation"]; got != "/feɪn/" {
		t.Fatalf("pronunciation was not filled from AI: %q", got)
	}
	rhymes := boosted.Metadata["rhymes"]
	for _, want := range []string{"drain", "rain", "vein", "main"} {
		if !strings.Contains(rhymes, want) {
			t.Fatalf("rhymes missing %q: %q", want, rhymes)
		}
	}
	for _, unwanted := range []string{"7th", "1st"} {
		if strings.Contains(rhymes, unwanted) {
			t.Fatalf("junk rhyme kept: %q in %q", unwanted, rhymes)
		}
	}
}

func TestBoostWordCandidatePreservesExistingPronunciationAndRhymes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"The breeze carried the whole day.","pronunciation":"/weɪk/","rhymes":["snake","lake"]}`}}},
		})
	}))
	defer server.Close()

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "boost-key"
	cfg.TextADayAIModels = []string{"boost-model"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	var logs bytes.Buffer
	service := &Service{
		config:           cfg,
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}
	choice := model.Candidate{
		Title: "ameliorate",
		Body:  "to make something better",
		Metadata: map[string]string{
			"meaning":       "to make something better",
			"pronunciation": "IY1 L IY0 E R EY2 T",
			"rhymes":        "celebrate, relate",
		},
	}
	boosted, changed, err := service.boostWordCandidate(context.Background(), model.StreamSpec{Source: model.SourceSpec{Kind: "vocab_csv"}}, choice)
	if err != nil {
		t.Fatalf("boostWordCandidate: %v", err)
	}
	if !changed {
		t.Fatal("expected the word candidate to be boosted")
	}
	if got := boosted.Metadata["pronunciation"]; got != "IY1 L IY0 E R EY2 T" {
		t.Fatalf("existing dictionary pronunciation was overwritten: %q", got)
	}
	if got := boosted.Metadata["rhymes"]; got != "celebrate, relate" {
		t.Fatalf("existing rhymes were overwritten: %q", got)
	}
}

func TestFormatWordBodyRendersAiPronunciationAndRhymes(t *testing.T) {
	body := formatWordBody(model.Candidate{
		Title: "foehn",
		Body:  "a warm dry wind",
		Metadata: map[string]string{
			"meaning":       "a warm dry wind blows",
			"pronunciation": "/feɪn/",
			"rhymes":        "drain, lane, rain, train, vein",
		},
	})
	for _, want := range []string{"🔊 /feɪn/", "🎵 drain, lane, rain, train, vein"} {
		if !strings.Contains(body, want) {
			t.Fatalf("word body missing %q:\n%s", want, body)
		}
	}
}

func TestFormatPronunciationOmitsNonCmuCompactNoise(t *testing.T) {
	for _, raw := range []string{"IYLYEREYT", "AWNIHNG", "AHNDERMAYNIHNG"} {
		if got := formatPronunciation(raw); got != "" {
			t.Fatalf("formatPronunciation(%q) = %q, want empty for compact encoding", raw, got)
		}
	}
	if got := formatPronunciation("IY1 L IY0 E R EY2 T"); got != "/ˈiːliːərˌeɪt/" {
		t.Fatalf("spaced ARPABET no longer parses: %q", got)
	}
}

func TestBoostWordCandidateFallbackOnModelFailure(t *testing.T) {
	calls := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		calls[req.Model]++
		if req.Model == "primary-failing" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"gateway error"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"sentence":"A clear sentence from fallback.","pronunciation":"/test/","rhymes":["best","rest"]}`}}},
		})
	}))
	defer server.Close()

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayAIAPIKey = "boost-key"
	cfg.TextADayAIModels = []string{"primary-failing", "secondary-working"}
	cfg.TextADayAIURLs = []string{server.URL + "/api/v1"}
	var logs bytes.Buffer
	service := &Service{
		config:           cfg,
		logger:           log.New(&logs, "", 0),
		quoteJudgeClient: server.Client(),
	}
	choice := model.Candidate{
		Title: "testword",
		Body:  "a word for testing",
		Metadata: map[string]string{
			"meaning": "a word for testing",
		},
	}
	boosted, changed, err := service.boostWordCandidate(context.Background(), model.StreamSpec{Source: model.SourceSpec{Kind: "vocab_csv"}}, choice)
	if err != nil {
		t.Fatalf("boostWordCandidate fallback failed: %v", err)
	}
	if !changed {
		t.Fatal("expected candidate to be boosted")
	}
	if boosted.Metadata["sentence"] != "A clear sentence from fallback." {
		t.Fatalf("unexpected sentence: %q", boosted.Metadata["sentence"])
	}
	if calls["primary-failing"] == 0 || calls["secondary-working"] == 0 {
		t.Fatalf("expected both models to be called on fallback, got %+v", calls)
	}
}
