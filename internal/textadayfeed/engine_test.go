// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package textadayfeed

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEngineFetchParseAndCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/chat/completions" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "Example Title summary."}}},
			})
			return
		}
		if got := r.URL.Query().Get("day"); got != "0706" {
			t.Fatalf("unexpected day query: %s", got)
		}
		_, _ = w.Write([]byte(`<html><body><output><id>demo-1</id><moddate>2026-07-06</moddate><day>0706</day><author>Alice</author><title>Example Title</title><resume>First line of resume. More text.</resume><header>Header text.</header><content>Content line one. Content line two.</content></output></body></html>`))
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{APIKey: "test-key", Model: "test-model", APIURL: server.URL + "/api/v1"}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	day := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	result, err := engine.Inspect(context.Background(), day)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if result.Document.Fields["title"] != "Example Title" {
		t.Fatalf("unexpected title: %#v", result.Document.Fields)
	}
	if len(result.Messages) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(result.Messages))
	}
	if !strings.Contains(result.Messages[0], "Details") || strings.HasPrefix(result.Messages[0], "Text of the day:\n\n") {
		t.Fatalf("unexpected details formatting: %q", result.Messages[0])
	}
	if strings.Contains(result.Messages[1], "resume. More\n") {
		t.Fatalf("resume still uses narrow wrapping: %q", result.Messages[1])
	}
	if !strings.Contains(result.Messages[4], "Example Title") {
		t.Fatalf("unexpected summary message: %q", result.Messages[4])
	}
	items, err := engine.CachedDays(context.Background())
	if err != nil {
		t.Fatalf("cached days: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 cached day, got %d", len(items))
	}
	if items[0].CachePath == "" || !strings.Contains(items[0].CachePath, filepath.Join("2026", "07")) {
		t.Fatalf("unexpected cache path: %#v", items[0])
	}
}

func TestCleanSummaryStripsPlayedBackPrompt(t *testing.T) {
	sourceBlock := "--- SOURCE ENTRY ---\n{\"day_key\": \"2026-07-06\"}\n--- END SOURCE ENTRY ---"

	// Whole prompt echoed back, then the actual summary.
	input := "Write the companion summary for this Text A Day entry. Follow all instructions exactly and use only the source data between the delimiters. Output only the companion summary text, with nothing else.\n\n" + sourceBlock + "\n\nThe passage is a meditation on wandering.\n"
	if got := cleanSummary(input); got != "The passage is a meditation on wandering." {
		t.Fatalf("cleanSummary() with echoed prompt = %q, want only summary text", got)
	}

	// Prefixes that models commonly prepend.
	for _, prefix := range []string{"Here is the companion summary:", "Companion summary:", "Companion note:", "Summary:", "The companion summary is:", "AI Summary:"} {
		if got := cleanSummary(prefix + " A short note."); got != "A short note." {
			t.Fatalf("cleanSummary() with prefix %q = %q, want only summary text", prefix, got)
		}
	}

	// Plain summary passed through untouched.
	if got := cleanSummary("  A clean summary. "); got != "A clean summary." {
		t.Fatalf("cleanSummary() plain = %q, want unchanged text", got)
	}
}

func TestAiPromptIncludesSourceEntryLayout(t *testing.T) {
	doc := Document{DayKey: "2026-07-06", Fields: map[string]string{"title": "Example Title"}}
	prompt := aiPrompt(doc)
	if !strings.Contains(prompt, "--- SOURCE ENTRY ---") || !strings.Contains(prompt, "--- END SOURCE ENTRY ---") {
		t.Fatalf("aiPrompt() missing source entry delimiters: %q", prompt)
	}
	if !strings.Contains(prompt, "Output only the companion summary text") {
		t.Fatalf("aiPrompt() missing explicit output-only instruction: %q", prompt)
	}
}

func TestEngineSummarizesViaAI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" || r.URL.Path == "/pilot":
			_, _ = w.Write([]byte(`<html><body><output><id>demo-1</id><moddate>2026-07-06</moddate><day>0706</day><author>Alice</author><title>Example Title</title><resume>First line of resume. More text.</resume><header>Header text.</header><content>Content line one. Content line two.</content></output></body></html>`))
		case r.URL.Path == "/api/v1/chat/completions":
			if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
				t.Fatalf("unexpected auth header: %s", got)
			}
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode summary request: %v", err)
			}
			if req["model"] != "test-model" {
				t.Fatalf("unexpected model: %#v", req["model"])
			}
			if _, ok := req["temperature"]; ok {
				t.Fatalf("unexpected temperature parameter: %#v", req["temperature"])
			}
			if _, ok := req["top_p"]; ok {
				t.Fatalf("unexpected top_p parameter: %#v", req["top_p"])
			}
			messages, ok := req["messages"].([]any)
			if !ok || len(messages) != 2 {
				t.Fatalf("unexpected chat messages: %#v", req["messages"])
			}
			userMessage, ok := messages[1].(map[string]any)
			userContent, contentOK := userMessage["content"].(string)
			if !ok || !contentOK || !strings.Contains(userContent, "Example Title") || !strings.Contains(userContent, "SOURCE ENTRY") {
				t.Fatalf("summary prompt is not grounded in source entry: %#v", messages[1])
			}
			if strings.Contains(userContent, "THEATER") {
				t.Fatalf("summary prompt contains unrelated content: %q", userContent)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "AI summary."}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{APIKey: "test-key", Model: "test-model", APIURL: server.URL + "/api/v1"}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	day := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	result, err := engine.Inspect(context.Background(), day)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !strings.Contains(result.Messages[4], "AI summary.") {
		t.Fatalf("unexpected summary message: %q", result.Messages[4])
	}
}

func TestEngineHealthCheckAcceptsReasoningContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "length",
				"message": map[string]any{
					"content":           "",
					"reasoning":         "model reached the provider",
					"reasoning_content": "model reached the provider",
				},
			}},
		})
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{APIKey: "test-key", Model: "configured-model", APIURL: server.URL}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()
	if err := engine.HealthCheck(context.Background()); err != nil {
		t.Fatalf("health check should accept reasoning content: %v", err)
	}
}

func TestEngineHealthCheckUsesConfiguredModel(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode health request: %v", err)
		}
		if request["model"] != "configured-model" {
			t.Fatalf("unexpected health model: %#v", request["model"])
		}
		if request["max_tokens"] != float64(healthCheckMaxTokens) {
			t.Fatalf("unexpected health max_tokens: %#v", request["max_tokens"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{APIKey: "test-key", Model: "configured-model", APIURL: server.URL}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()
	if err := engine.HealthCheck(context.Background()); err != nil {
		t.Fatalf("health check: %v", err)
	}
	if err := engine.HealthCheck(context.Background()); err != nil {
		t.Fatalf("second health check: %v", err)
	}
	if requests != 2 {
		t.Fatalf("health checks used cached response: got %d requests, want 2", requests)
	}
}

func TestEngineHealthCheckRequiresConfiguredModel(t *testing.T) {
	engine, err := New(t.TempDir(), "https://example.com", Options{APIKey: "test-key", APIURL: "https://ai.example.com/v1"}, nil, nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()
	if err := engine.HealthCheck(context.Background()); !errors.Is(err, errAIModelRequired) {
		t.Fatalf("expected model error, got %v", err)
	}
}

func TestEngineHealthCheckRejectsEmptyContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":""}}]}`)
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), "https://source.example.com", Options{
		APIKey: "test-key",
		Model:  "test-model",
		APIURL: server.URL,
	}, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	if err := engine.HealthCheck(context.Background()); err == nil || !strings.Contains(err.Error(), "empty content") {
		t.Fatalf("HealthCheck() error = %v, want empty-content failure", err)
	}
}

func TestEngineRequiresAIAPIKey(t *testing.T) {
	fetched := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched = true
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	_, err = engine.Inspect(context.Background(), time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, errAIAPIKeyRequired) {
		t.Fatalf("expected missing API key error, got %v", err)
	}
	if fetched {
		t.Fatal("source fetched without an AI API key")
	}
}

func TestEngineRequiresAIAPIURLWhenConfigured(t *testing.T) {
	if _, err := New(t.TempDir(), "https://example.com", Options{APIKey: "test-key", Model: "test-model"}, nil, nil); err == nil || !strings.Contains(err.Error(), "AI API URL is required") {
		t.Fatalf("expected AI API URL error, got %v", err)
	}
}

func TestEngineFailsWhenAISummaryFails(t *testing.T) {
	completionCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/pilot":
			_, _ = w.Write([]byte(`<html><body><output><id>demo-1</id><title>Example Title</title><author>Alice</author><resume>First line.</resume><header>Header text.</header><content>Content line.</content></output></body></html>`))
		case "/api/v1/chat/completions":
			completionCalls++
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{APIKey: "test-key", Model: "test-model", APIURL: server.URL + "/api/v1"}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	day := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	if _, err := engine.Inspect(context.Background(), day); err == nil || !strings.Contains(err.Error(), "generate Text A Day summary") {
		t.Fatalf("expected summary error, got %v", err)
	}
	if _, err := engine.Inspect(context.Background(), day); err == nil || !strings.Contains(err.Error(), "failure backoff") {
		t.Fatalf("expected summary backoff error, got %v", err)
	}
	if completionCalls != aiMaxAttempts {
		t.Fatalf("expected failed request to enter backoff, got %d completion calls", completionCalls)
	}
}

func TestEngineModelFallbackOnEmptyOrFailure(t *testing.T) {
	primaryCalled := 0
	fallbackCalled := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/pilot":
			_, _ = w.Write([]byte(`<html><body><output><id>demo-1</id><title>Example Title</title><author>Alice</author><resume>First line.</resume><header>Header text.</header><content>Content line.</content></output></body></html>`))
		case "/api/v1/chat/completions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			model := req["model"]
			if model == "primary-model" {
				primaryCalled++
				// Return empty content (e.g. reasoning exhausted max_tokens)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{"finish_reason": "length", "message": map[string]any{"content": "", "reasoning": "thought..."}}},
				})
				return
			}
			if model == "fallback-model" {
				fallbackCalled++
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{"finish_reason": "stop", "message": map[string]any{"content": "Fallback summary."}}},
				})
				return
			}
			http.Error(w, "unknown model", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{
		APIKey:  "test-key",
		Models:  []string{"primary-model", "fallback-model"},
		APIURLs: []string{server.URL + "/api/v1"},
	}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	day := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	result, err := engine.Inspect(context.Background(), day)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !strings.Contains(result.Messages[4], "Fallback summary.") {
		t.Fatalf("unexpected summary message: %q", result.Messages[4])
	}
	if primaryCalled == 0 || fallbackCalled == 0 {
		t.Fatalf("expected both primary (%d) and fallback (%d) to be called", primaryCalled, fallbackCalled)
	}
}
