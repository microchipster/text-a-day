package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenRouterChatCompletionRetriesEmptyResponse(t *testing.T) {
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
	var response openRouterChatCompletionResponse
	if err := service.openRouterChatCompletion(context.Background(), "test-key", server.URL, map[string]string{"model": "test-model"}, &response); err != nil {
		t.Fatalf("completion: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected one retry, got %d calls", calls)
	}
}

func TestOpenRouterChatCompletionReportsErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid model"}}`))
	}))
	defer server.Close()

	service := &Service{quoteJudgeClient: server.Client()}
	var response openRouterChatCompletionResponse
	err := service.openRouterChatCompletion(context.Background(), "test-key", server.URL, map[string]string{"model": "bad-model"}, &response)
	if err == nil || !strings.Contains(err.Error(), "invalid model") {
		t.Fatalf("expected OpenRouter error body, got %v", err)
	}
}
