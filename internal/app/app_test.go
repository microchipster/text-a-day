package app

import (
	"context"
	"encoding/json"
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
		if r.URL.Path == "/api/v1/chat/completions" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"A useful summary."}}]}`))
			return
		}
		_, _ = w.Write([]byte(`<html><body><output><id>text-a-day-001</id><title>Why the river matters</title><resume>The river is a recurring image, and the essay uses it to anchor memory.</resume><header>A small essay about attention and place.</header><content>Rivers keep moving even when we do not. The piece argues that attention is a form of stewardship.</content></output></body></html>`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.TextADayOpenRouterAPIKey = "test-key"
	cfg.TextADayOpenRouterModel = "test-model"
	cfg.TextADayOpenRouterBaseURL = server.URL + "/api/v1"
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
	cfg.TextADayOpenRouterAPIKey = "test-key"
	cfg.TextADayOpenRouterModel = "test-model"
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
	now := time.Date(2026, 8, 12, 9, 15, 0, 0, time.UTC)
	result, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now)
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
	if !strings.Contains(strings.Join(memory.Posts[0].Messages, "\n\n"), "📅 ") {
		t.Fatalf("quote fallback missing daily header: %#v", memory.Posts[0].Messages)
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
	now := time.Date(2026, 8, 12, 9, 15, 0, 0, time.UTC)
	result, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now)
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
	posted := strings.Join(memory.Posts[0].Messages, "\n\n")
	if !strings.Contains(posted, "📅 ") {
		t.Fatalf("quote missing daily header: %+v", memory.Posts[0])
	}
	if strings.Contains(strings.SplitN(posted, "\n\n", 2)[1], "Good Author\n\n") {
		t.Fatalf("quote author appeared at top: %s", posted)
	}
	if !strings.Contains(posted, "— Good Author") {
		t.Fatalf("quote author missing from bottom: %s", posted)
	}
	if _, err := service.RepeatStream(context.Background(), "quote-of-the-day", now.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("repeat quote-of-the-day: %v", err)
	}
	if len(memory.Posts) != 2 {
		t.Fatalf("expected repeated quote post, got %d", len(memory.Posts))
	}
	repeated := strings.Join(memory.Posts[1].Messages, "\n\n")
	if !strings.Contains(repeated, "📅 Thursday · 13 August 2026") {
		t.Fatalf("repeat quote missing current daily header: %s", repeated)
	}
	if strings.HasPrefix(strings.SplitN(repeated, "\n\n", 2)[1], "Good Author") {
		t.Fatalf("repeat quote author appeared at top: %s", repeated)
	}
	if !strings.Contains(repeated, "— Good Author") {
		t.Fatalf("repeat quote lost bottom attribution: %s", repeated)
	}
	if !strings.Contains(result, "posted quote-of-the-day") {
		t.Fatalf("unexpected result: %q", result)
	}
}

func TestPreviewStreamBoostsWordSentence(t *testing.T) {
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
	cfg.TextADayOpenRouterAPIKey = "summary-key"
	cfg.TextADayOpenRouterModel = "summary-model"
	cfg.TextADayOpenRouterBaseURL = server.URL + "/api/v1"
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
	if got := result.Candidate.Metadata["sentence_original"]; got != "The train carried a hush of strangers." {
		t.Fatalf("unexpected original sentence %q", got)
	}
	if !strings.Contains(result.Candidate.Body, "an awareness of the lives of others") || !strings.Contains(result.Candidate.Body, "Sonder drifted through the station like a secret constellation.") {
		t.Fatalf("unexpected boosted body: %q", result.Candidate.Body)
	}
}

func TestRunStreamKeepsOriginalWordSentenceWhenBoostUnavailable(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "words.csv")
	if err := os.WriteFile(corpusPath, []byte("1,sonder,an awareness of the lives of others,The train carried a hush of strangers.\n"), 0o644); err != nil {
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
	cfg.TextADayOpenRouterAPIKey = "summary-key"
	cfg.TextADayOpenRouterModel = "summary-model"
	cfg.TextADayOpenRouterBaseURL = server.URL + "/api/v1"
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
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	service.quoteJudgeClient = server.Client()
	memory, ok := service.poster.(*poster.MemoryPoster)
	if !ok {
		t.Fatalf("expected memory poster, got %T", service.poster)
	}
	if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], time.Now().UTC()); err != nil {
		t.Fatalf("run stream: %v", err)
	}
	if len(memory.Posts) != 1 {
		t.Fatalf("expected 1 post, got %d", len(memory.Posts))
	}
	if got := memory.Posts[0].Body; !strings.Contains(got, "an awareness of the lives of others") || !strings.Contains(got, "The train carried a hush of strangers.") {
		t.Fatalf("expected original word sentence to remain, got %q", got)
	}
	if _, ok := memory.Posts[0].Metadata["sentence_original"]; ok {
		t.Fatalf("did not expect original sentence marker when boost fails")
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
	cfg.TextADayOpenRouterAPIKey = "summary-key"
	cfg.TextADayOpenRouterModel = "summary-model"
	cfg.TextADayOpenRouterBaseURL = server.URL + "/api/v1"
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
		"💬 Sonder drifted through the station like a secret constellation.",
		"🔁 ➕ empathy, awareness\n➖ insularity",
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
			"meaning":      "to make something better",
			"sentence":     "Good habits can ameliorate a rough day.",
			"definition":   "to improve something harmful or unsatisfactory",
			"etymology":    "from Latin melior, better",
			"synonyms":     "improve, enhance, better",
			"antonyms":     "worsen, impair",
			"examples":     "The new policy ameliorated the burden.",
			"translations": "French: ameliorer",
			"rhymes":       "celebrate, create, elevate, relate, nominate, ornate, imitate, vibrate, extra-rhyme",
		},
	})
	for _, want := range []string{
		"📖 to improve something harmful or unsatisfactory",
		"🧬 from Latin melior, better",
		"💬 Good habits can ameliorate a rough day.",
		"🔁 ➕ improve, enhance, better\n➖ worsen, impair",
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
	for _, want := range []string{"🔁 ➕ improve, better\n➖ worsen", "🎵 accelerate, celebrate"} {
		if !strings.Contains(posted, want) {
			t.Fatalf("repeat did not refresh dictionary metadata %q:\n%s", want, posted)
		}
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
		if _, err := service.runStream(context.Background(), service.ConfiguredStreams()[0], now); err != nil {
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
