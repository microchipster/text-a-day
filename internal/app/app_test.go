package app

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"textaday/internal/config"
	"textaday/internal/model"
	"textaday/internal/poster"
)

func TestPreviewStream(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><output><id>text-a-day-001</id><title>Why the river matters</title><resume>The river is a recurring image, and the essay uses it to anchor memory.</resume><header>A small essay about attention and place.</header><content>Rivers keep moving even when we do not. The piece argues that attention is a form of stewardship.</content></output></body></html>`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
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
}

func TestPinnedRoomIDIsPersistedAndUsed(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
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

func TestRunStreamSkipsRejectedQuoteAndFallsBack(t *testing.T) {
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
	cfg.QuoteOpenRouterAPIKey = "quote-key"
	cfg.QuoteOpenRouterModel = "test-model"
	cfg.QuoteOpenRouterFallback = "openrouter/free"
	cfg.QuoteOpenRouterBaseURL = server.URL + "/api/v1"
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
	result, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], time.Now().UTC())
	if err != nil {
		t.Fatalf("run stream: %v", err)
	}
	if !strings.Contains(result, "fallback warning") {
		t.Fatalf("expected fallback warning, got %q", result)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected 1 posted message, got %d", len(memory.Posts))
	}
	if got := memory.Posts[0].ItemID; got != "old-1" {
		t.Fatalf("expected fallback item old-1, got %q", got)
	}
	if got := memory.Posts[0].Messages; len(got) == 0 || !strings.Contains(got[0], "rejected by AI") {
		t.Fatalf("unexpected fallback warning: %#v", got)
	}
	if !service.store.NeverShow("q1") {
		t.Fatalf("expected rejected quote to be marked never-show")
	}
}

func TestRunStreamContinuesWhenQuoteJudgeIsUnavailable(t *testing.T) {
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
	cfg.QuoteOpenRouterAPIKey = "quote-key"
	cfg.QuoteOpenRouterModel = "test-model"
	cfg.QuoteOpenRouterFallback = "openrouter/free"
	cfg.QuoteOpenRouterBaseURL = server.URL + "/api/v1"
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
	result, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], time.Now().UTC())
	if err != nil {
		t.Fatalf("run stream: %v", err)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected 1 posted message, got %d", len(memory.Posts))
	}
	if got := memory.Posts[0].Title; got != "Good Author" {
		t.Fatalf("expected quote candidate to post, got title %q", got)
	}
	if service.store.NeverShow("q1") {
		t.Fatalf("did not expect judge outage to mark quote never-show")
	}
	if !strings.Contains(result, "posted quote-of-the-day") {
		t.Fatalf("unexpected result: %q", result)
	}
}
