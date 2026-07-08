package textadayfeed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEngineFetchParseAndCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("day"); got != "0706" {
			t.Fatalf("unexpected day query: %s", got)
		}
		_, _ = w.Write([]byte(`<html><body><output><id>demo-1</id><moddate>2026-07-06</moddate><day>0706</day><author>Alice</author><title>Example Title</title><resume>First line of resume. More text.</resume><header>Header text.</header><content>Content line one. Content line two.</content></output></body></html>`))
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{}, server.Client(), nil)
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

func TestEngineSummarizesViaOpenRouter(t *testing.T) {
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
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "OpenRouter summary."}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engine, err := New(t.TempDir(), server.URL, Options{OpenRouterAPIKey: "test-key", OpenRouterModel: "test-model", OpenRouterBaseURL: server.URL + "/api/v1"}, server.Client(), nil)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer engine.Close()

	day := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	result, err := engine.Inspect(context.Background(), day)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !strings.Contains(result.Messages[4], "OpenRouter summary.") {
		t.Fatalf("unexpected summary message: %q", result.Messages[4])
	}
}
