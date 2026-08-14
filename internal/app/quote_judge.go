package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"textaday/internal/model"
	"textaday/internal/textadayfeed"
)

const (
	quoteJudgeMaxAttempts = 3
	quoteJudgeRetryDelay  = 250 * time.Millisecond
)

type openRouterChatCompletionRequest struct {
	Model       string                  `json:"model"`
	Messages    []openRouterChatMessage `json:"messages"`
	Temperature float64                 `json:"temperature,omitempty"`
	TopP        float64                 `json:"top_p,omitempty"`
	MaxTokens   int                     `json:"max_tokens,omitempty"`
}

type openRouterChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openRouterChatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (s *Service) isQuoteSource(spec model.StreamSpec) bool {
	switch normalizeKind(spec.Source.Kind) {
	case "quote_csv", "quote", "quote_text", "quote_plaintext":
		return true
	default:
		return false
	}
}

func (s *Service) shouldSkipQuoteCandidate(ctx context.Context, spec model.StreamSpec, candidate model.Candidate) (bool, string, bool, error) {
	apiKey, baseURL, models := s.quoteJudgeSettings()
	if apiKey == "" {
		return false, "", false, nil
	}
	if len(models) == 0 {
		return false, "", false, errors.New("quote judge OpenRouter model is required")
	}
	prompt := quoteJudgePrompt(spec, candidate)
	var lastErr error
	for _, modelName := range models {
		decision, err := s.requestQuoteDecision(ctx, apiKey, baseURL, modelName, prompt)
		if err != nil {
			lastErr = fmt.Errorf("model %s: %w", modelName, err)
			continue
		}
		return !decision.Approve, decision.Reason, true, nil
	}
	return false, "", false, lastErr
}

func (s *Service) quoteJudgeSettings() (string, string, []string) {
	apiKey := strings.TrimSpace(s.config.QuoteOpenRouterAPIKey)
	if apiKey == "" {
		apiKey = strings.TrimSpace(s.config.TextADayOpenRouterAPIKey)
	}
	baseURL := strings.TrimSpace(s.config.QuoteOpenRouterBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(s.config.TextADayOpenRouterBaseURL)
	}
	if baseURL == "" {
		baseURL = textadayfeed.DefaultOpenRouterBaseURL
	}
	model := strings.TrimSpace(s.config.QuoteOpenRouterModel)
	if model == "" {
		model = strings.TrimSpace(s.config.TextADayOpenRouterModel)
	}
	models := []string{}
	if model != "" {
		models = append(models, model)
	}
	fallback := strings.TrimSpace(s.config.QuoteOpenRouterFallback)
	if fallback != "" && (len(models) == 0 || fallback != models[0]) {
		models = append(models, fallback)
	}
	return apiKey, baseURL, models
}

func (s *Service) quoteJudgeHealthCheck(ctx context.Context) error {
	apiKey, baseURL, models := s.quoteJudgeSettings()
	if apiKey == "" {
		return nil
	}
	if len(models) == 0 {
		return errors.New("quote judge OpenRouter model is required")
	}
	requestBody := openRouterChatCompletionRequest{
		Model: models[0],
		Messages: []openRouterChatMessage{{
			Role:    "user",
			Content: "Reply with OK.",
		}},
		MaxTokens: 1,
	}
	key := requestCacheKey("quote-health", apiKey, baseURL, models[0], "Reply with OK.")
	if cached, ok, backoff := s.cachedRequest(key, cacheNow()); ok {
		var response openRouterChatCompletionResponse
		if err := json.Unmarshal([]byte(cached), &response); err == nil && len(response.Choices) > 0 {
			return nil
		}
	} else if backoff {
		return fmt.Errorf("OpenRouter quote judge health check is in failure backoff for model %q", models[0])
	}
	var response openRouterChatCompletionResponse
	if err := s.openRouterChatCompletion(ctx, apiKey, baseURL, requestBody, &response); err != nil {
		_ = s.cacheRequestFailure(key, cacheNow())
		return fmt.Errorf("OpenRouter quote judge health check failed for model %q: %w", models[0], err)
	}
	if len(response.Choices) == 0 {
		_ = s.cacheRequestFailure(key, cacheNow())
		return fmt.Errorf("OpenRouter quote judge health check returned no choices for model %q", models[0])
	}
	if data, err := json.Marshal(response); err == nil {
		_ = s.cacheRequestSuccess(key, string(data))
	}
	return nil
}

func (s *Service) requestQuoteDecision(ctx context.Context, apiKey, baseURL, modelName, prompt string) (quoteDecision, error) {
	key := requestCacheKey("quote-judge", apiKey, baseURL, modelName, prompt)
	if cached, ok, backoff := s.cachedRequest(key, cacheNow()); ok {
		var decision quoteDecision
		if err := json.Unmarshal([]byte(cached), &decision); err == nil {
			return decision, nil
		}
	} else if backoff {
		return quoteDecision{}, errors.New("quote judge request is in failure backoff")
	}
	requestBody := openRouterChatCompletionRequest{
		Model:       modelName,
		Temperature: 0,
		TopP:        1,
		MaxTokens:   120,
		Messages: []openRouterChatMessage{
			{Role: "system", Content: "You judge whether text is a self-contained quote of the day. Reject narrative, scene setting, plot exposition, erotic passages, dialogue fragments, and book or chapter excerpts even when attribution is present. Approve unusual but self-contained insights. Reply with JSON only: {\"approve\":true|false,\"reason\":\"short reason\"}. If genuinely unsure, approve."},
			{Role: "user", Content: prompt},
		},
	}
	var lastErr error
	for attempt := 1; attempt <= quoteJudgeMaxAttempts; attempt++ {
		var response openRouterChatCompletionResponse
		if err := s.openRouterChatCompletion(ctx, apiKey, baseURL, requestBody, &response); err != nil {
			_ = s.cacheRequestFailure(key, cacheNow())
			return quoteDecision{}, err
		}
		if len(response.Choices) == 0 {
			lastErr = errors.New("openrouter response did not include choices")
		} else if decision, err := decodeQuoteDecision(response.Choices[0].Message.Content); err == nil {
			data, marshalErr := json.Marshal(decision)
			if marshalErr != nil {
				return quoteDecision{}, marshalErr
			}
			if cacheErr := s.cacheRequestSuccess(key, string(data)); cacheErr != nil {
				return quoteDecision{}, cacheErr
			}
			return decision, nil
		} else {
			lastErr = err
		}
		if attempt < quoteJudgeMaxAttempts {
			if err := waitForQuoteJudgeRetry(ctx, attempt+1); err != nil {
				return quoteDecision{}, err
			}
		}
	}
	_ = s.cacheRequestFailure(key, cacheNow())
	return quoteDecision{}, lastErr
}

func (s *Service) openRouterChatCompletion(ctx context.Context, apiKey, baseURL string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := s.quoteJudgeClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	var lastErr error
	for attempt := 1; attempt <= quoteJudgeMaxAttempts; attempt++ {
		if attempt > 1 {
			if err := waitForQuoteJudgeRetry(ctx, attempt); err != nil {
				return err
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+apiKey)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("HTTP-Referer", "https://github.com/textaday/textaday")
		request.Header.Set("X-Title", "textaday")
		response, err := client.Do(request)
		if err != nil {
			lastErr = err
			continue
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			status := response.StatusCode
			message, readErr := io.ReadAll(io.LimitReader(response.Body, 4096))
			response.Body.Close()
			lastErr = fmt.Errorf("openrouter chat completion: %s: %s", response.Status, strings.TrimSpace(string(message)))
			if readErr != nil {
				lastErr = fmt.Errorf("%w (reading error body: %v)", lastErr, readErr)
			}
			if !retryableQuoteJudgeStatus(status) {
				return lastErr
			}
			continue
		}
		decodeErr := json.NewDecoder(response.Body).Decode(out)
		response.Body.Close()
		if decodeErr == nil {
			return nil
		}
		lastErr = fmt.Errorf("decode openrouter response: %w", decodeErr)
	}
	return lastErr
}

func retryableQuoteJudgeStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= 500
}

func waitForQuoteJudgeRetry(ctx context.Context, attempt int) error {
	delay := quoteJudgeRetryDelay * time.Duration(1<<(attempt-2))
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type quoteDecision struct {
	Approve bool
	Reason  string
}

func decodeQuoteDecision(raw string) (quoteDecision, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return quoteDecision{}, errors.New("openrouter response was empty")
	}
	if idx := strings.Index(raw, "{"); idx >= 0 {
		raw = raw[idx:]
	}
	if idx := strings.LastIndex(raw, "}"); idx >= 0 {
		raw = raw[:idx+1]
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return quoteDecision{}, err
	}
	decision := quoteDecision{}
	decisionFound := false
	if value, ok := payload["approve"]; ok {
		decisionFound = true
		decision.Approve = truthy(value)
	} else if value, ok := payload["approved"]; ok {
		decisionFound = true
		decision.Approve = truthy(value)
	} else if value, ok := payload["reject"]; ok {
		decisionFound = true
		decision.Approve = !truthy(value)
	}
	if !decisionFound {
		return quoteDecision{}, errors.New("openrouter response did not include an approval decision")
	}
	if value, ok := payload["reason"]; ok {
		decision.Reason = strings.TrimSpace(fmt.Sprint(value))
	}
	if decision.Reason == "" {
		if value, ok := payload["explanation"]; ok {
			decision.Reason = strings.TrimSpace(fmt.Sprint(value))
		}
	}
	if !decision.Approve && decision.Reason == "" {
		decision.Reason = "quote rejected by OpenRouter"
	}
	return decision, nil
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "y", "approve", "approved", "accept", "accepted":
			return true
		case "0", "false", "no", "n", "reject", "rejected", "deny", "denied":
			return false
		default:
			return false
		}
	case float64:
		return v != 0
	case int:
		return v != 0
	default:
		return false
	}
}

func quoteJudgePrompt(spec model.StreamSpec, candidate model.Candidate) string {
	var builder strings.Builder
	builder.WriteString("Assess whether this candidate is a good quote of the day.\n")
	builder.WriteString("Approve self-contained statements expressing an idea, observation, argument, or insight, including unusual or literary wording.\n")
	builder.WriteString("Reject narrative excerpts: scene setting, plot exposition, character description, erotic or sexual passages, dialogue fragments, chapter/book excerpts, and text that needs surrounding context. Also reject filler, nonsense, duplicated boilerplate, and non-quote text.\n")
	builder.WriteString("A named author does not make story prose a quote. Judge the text itself. If genuinely unsure after these tests, approve. Return JSON only.\n\n")
	builder.WriteString("Calibration examples (follow these labels):\n")
	builder.WriteString("BAD — Brittany Comeaux, Deliverance: a narrative passage about the kingdom of Daldussa invading Cierith, murdering its king and queen, and their young daughter watching in horror.\n")
	builder.WriteString("GOOD — Henry Havelock Ellis: \"What we call progress is the exchange of one nuisance for another nuisance.\"\n")
	builder.WriteString("GOOD — Sunday Adelaja: \"Tragically though, it is that same life that is often least treasured or valued by men who possess it.\"\n")
	builder.WriteString("BAD — Stormzy: \"It was my dream to come to Oxford and study political science.\"\n\n")
	fmt.Fprintf(&builder, "stream: %s\n", spec.ID)
	fmt.Fprintf(&builder, "title: %s\n", strings.TrimSpace(candidate.Title))
	fmt.Fprintf(&builder, "body:\n%s\n", strings.TrimSpace(candidate.Body))
	return builder.String()
}
