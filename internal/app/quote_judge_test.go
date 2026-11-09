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

	"textaday/internal/config"
	"textaday/internal/model"
)

func TestAIChatCompletionRetriesEmptyResponse(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"approve":true}`}}},
		})
	}))
	defer server.Close()

	service := &Service{quoteJudgeClient: server.Client()}
	var response chatCompletionResponse
	if err := service.chatCompletion(context.Background(), "test-key", server.URL, map[string]string{"model": "test-model"}, &response); err != nil {
		t.Fatalf("completion: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected one retry, got %d calls", calls)
	}
}

func TestRequestQuoteDecisionRetriesEmptyContent(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		content := ""
		if calls > 1 {
			content = `{"approve":true,"reason":"clear attribution"}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	defer server.Close()

	service := &Service{quoteJudgeClient: server.Client()}
	decision, err := service.requestQuoteDecision(context.Background(), "test-key", server.URL, "test-model", quoteJudgePrompt(model.StreamSpec{ID: "quotes"}, model.Candidate{Title: "Ada Lovelace", Body: "A quote."}))
	if err != nil {
		t.Fatalf("decision: %v", err)
	}
	if !decision.Approve || calls != 2 {
		t.Fatalf("unexpected decision/calls: %+v/%d", decision, calls)
	}
}

func TestQuoteJudgePromptIncludesCalibrationExamples(t *testing.T) {
	prompt := quoteJudgePrompt(model.StreamSpec{ID: "quotes"}, model.Candidate{Title: "Example", Body: "A candidate."})
	for _, want := range []string{
		"BAD — Brittany Comeaux, Deliverance",
		"BAD — Ashly Lorenzana, Speed Needles",
		"GOOD — Henry Havelock Ellis",
		"What we call progress is the exchange of one nuisance for another nuisance.",
		"GOOD — Sunday Adelaja",
		"Tragically though, it is that same life",
		"BAD — Stormzy",
		"Oxford and study political science",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("calibration prompt missing %q: %s", want, prompt)
		}
	}
}

func TestAIChatCompletionReportsErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid model"}}`))
	}))
	defer server.Close()

	service := &Service{quoteJudgeClient: server.Client()}
	var response chatCompletionResponse
	err := service.chatCompletion(context.Background(), "test-key", server.URL, map[string]string{"model": "bad-model"}, &response)
	if err == nil || !strings.Contains(err.Error(), "invalid model") {
		t.Fatalf("expected AI error body, got %v", err)
	}
}

func TestQuoteJudgeHealthCheck(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
			})
		}))
		defer server.Close()

		service := &Service{
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURLs: []string{server.URL}, QuoteAIModels: []string{"model-1"}},
			quoteJudgeClient: server.Client(),
		}
		if err := service.quoteJudgeHealthCheck(context.Background()); err != nil {
			t.Fatalf("quoteJudgeHealthCheck() unexpected error: %v", err)
		}
	})

	t.Run("accepts reasoning-only response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content":           "",
						"reasoning_content": "thinking about OK",
					},
				}},
			})
		}))
		defer server.Close()

		service := &Service{
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURLs: []string{server.URL}, QuoteAIModels: []string{"model-1"}},
			quoteJudgeClient: server.Client(),
		}
		if err := service.quoteJudgeHealthCheck(context.Background()); err != nil {
			t.Fatalf("quoteJudgeHealthCheck() should accept reasoning content: %v", err)
		}
	})

	t.Run("rejects empty response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{"content": ""},
				}},
			})
		}))
		defer server.Close()

		service := &Service{
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURLs: []string{server.URL}, QuoteAIModels: []string{"model-1"}},
			quoteJudgeClient: server.Client(),
		}
		if err := service.quoteJudgeHealthCheck(context.Background()); err == nil || !strings.Contains(err.Error(), "empty content") {
			t.Fatalf("quoteJudgeHealthCheck() = %v, want empty content error", err)
		}
	})

	t.Run("fallback to secondary endpoint", func(t *testing.T) {
		calls := make(map[string]int)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req chatCompletionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			calls[req.Model]++
			if req.Model == "failing-model" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"overloaded"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
			})
		}))
		defer server.Close()

		service := &Service{
			config: config.Config{
				QuoteAIAPIKey: "key",
				QuoteAIURLs:   []string{server.URL},
				QuoteAIModels: []string{"failing-model", "working-model"},
			},
			quoteJudgeClient: server.Client(),
		}
		if err := service.quoteJudgeHealthCheck(context.Background()); err != nil {
			t.Fatalf("quoteJudgeHealthCheck() fallback error: %v", err)
		}
		if calls["failing-model"] == 0 || calls["working-model"] == 0 {
			t.Fatalf("expected calls to both models, got: %+v", calls)
		}
	})
}

func TestShouldSkipQuoteCandidateFallback(t *testing.T) {
	calls := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		calls[req.Model]++
		if req.Model == "failing-model" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"gateway error"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"approve":true,"reason":"philosophical thought"}`}}},
		})
	}))
	defer server.Close()

	service := &Service{
		config: config.Config{
			QuoteAIAPIKey: "key",
			QuoteAIURLs:   []string{server.URL},
			QuoteAIModels: []string{"failing-model", "fallback-model"},
		},
		quoteJudgeClient: server.Client(),
		logger:           log.New(io.Discard, "", 0),
	}
	skip, reason, judged, err := service.shouldSkipQuoteCandidate(context.Background(), model.StreamSpec{ID: "quote-of-the-day", Source: model.SourceSpec{Kind: "quote_csv"}}, model.Candidate{ItemID: "1", Title: "Marcus Aurelius", Body: "Waste no more time arguing what a good man should be. Be one."})
	if err != nil {
		t.Fatalf("shouldSkipQuoteCandidate() error: %v", err)
	}
	if !judged || skip || reason != "philosophical thought" {
		t.Fatalf("unexpected result: skip=%t, reason=%q, judged=%t", skip, reason, judged)
	}
	if calls["failing-model"] == 0 || calls["fallback-model"] == 0 {
		t.Fatalf("expected both models called on fallback, got %+v", calls)
	}
}
