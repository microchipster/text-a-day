package app

import (
	"context"
	"encoding/json"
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
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURL: server.URL, QuoteAIModel: "model-1"},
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
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURL: server.URL, QuoteAIModel: "model-1"},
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
			config:           config.Config{QuoteAIAPIKey: "key", QuoteAIURL: server.URL, QuoteAIModel: "model-1"},
			quoteJudgeClient: server.Client(),
		}
		if err := service.quoteJudgeHealthCheck(context.Background()); err == nil || !strings.Contains(err.Error(), "empty content") {
			t.Fatalf("quoteJudgeHealthCheck() = %v, want empty content error", err)
		}
	})
}
