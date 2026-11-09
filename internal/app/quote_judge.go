// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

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
)

const (
	quoteJudgeMaxAttempts     = 3
	quoteJudgeRetryDelay      = 250 * time.Millisecond
	quoteJudgeHealthMaxTokens = 128
)

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature,omitempty"`
	TopP        float64       `json:"top_p,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type responseMessage struct {
	Content          json.RawMessage `json:"content"`
	Reasoning        json.RawMessage `json:"reasoning"`
	ReasoningContent json.RawMessage `json:"reasoning_content"`
}

type chatCompletionResponse struct {
	Choices []struct {
		FinishReason string          `json:"finish_reason"`
		Message      responseMessage `json:"message"`
	} `json:"choices"`
}

func chatResponseContent(msg responseMessage) (string, error) {
	raw := msg.Content
	if len(raw) == 0 || string(raw) == "null" || string(raw) == `""` {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var builder strings.Builder
		for _, part := range parts {
			builder.WriteString(part.Text)
		}
		return builder.String(), nil
	}
	return "", errors.New("unsupported message content format")
}

type aiEndpoint struct {
	Model  string
	APIURL string
}

func resolveAIEndpoints(models []string, urls []string) []aiEndpoint {
	if len(models) == 0 && len(urls) == 0 {
		return nil
	}
	resolvedURLs := urls
	if len(resolvedURLs) == 0 {
		resolvedURLs = []string{"https://openrouter.ai/api/v1"}
	}
	resolvedModels := models
	if len(resolvedModels) == 0 {
		resolvedModels = []string{"~deepseek/deepseek-v4-flash-latest"}
	}
	maxLen := len(resolvedModels)
	if len(resolvedURLs) > maxLen {
		maxLen = len(resolvedURLs)
	}
	endpoints := make([]aiEndpoint, 0, maxLen)
	for i := 0; i < maxLen; i++ {
		model := resolvedModels[len(resolvedModels)-1]
		if i < len(resolvedModels) {
			model = resolvedModels[i]
		}
		apiURL := resolvedURLs[len(resolvedURLs)-1]
		if i < len(resolvedURLs) {
			apiURL = resolvedURLs[i]
		}
		if model != "" && apiURL != "" {
			endpoints = append(endpoints, aiEndpoint{Model: model, APIURL: apiURL})
		}
	}
	return endpoints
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
	apiKey, endpoints := s.quoteJudgeEndpoints()
	if apiKey == "" {
		return false, "", false, nil
	}
	if len(endpoints) == 0 {
		return false, "", false, errors.New("quote judge AI configuration is missing endpoints")
	}
	prompt := quoteJudgePrompt(spec, candidate)
	var lastErr error
	for _, ep := range endpoints {
		s.logger.Printf("quote judge: evaluating candidate %s (%q by %q) with model %s on %s", candidate.ItemID, candidate.Title, candidate.Metadata["author"], ep.Model, ep.APIURL)
		start := time.Now()
		decision, err := s.requestQuoteDecision(ctx, apiKey, ep.APIURL, ep.Model, prompt)
		if err != nil {
			s.logger.Printf("quote judge: model %s on %s evaluation failed in %v: %v", ep.Model, ep.APIURL, time.Since(start), err)
			lastErr = fmt.Errorf("model %s on %s: %w", ep.Model, ep.APIURL, err)
			continue
		}
		s.logger.Printf("quote judge: model %s on %s decided approve=%t in %v (reason=%q)", ep.Model, ep.APIURL, decision.Approve, time.Since(start), decision.Reason)
		return !decision.Approve, decision.Reason, true, nil
	}
	return false, "", false, lastErr
}

func (s *Service) quoteJudgeEndpoints() (string, []aiEndpoint) {
	apiKey := strings.TrimSpace(s.config.QuoteAIAPIKey)
	if apiKey == "" {
		apiKey = strings.TrimSpace(s.config.TextADayAIAPIKey)
	}
	models := s.config.QuoteModels()
	urls := s.config.QuoteURLs()
	return apiKey, resolveAIEndpoints(models, urls)
}

func (s *Service) quoteJudgeHealthCheck(ctx context.Context) error {
	apiKey, endpoints := s.quoteJudgeEndpoints()
	if apiKey == "" {
		return nil
	}
	if len(endpoints) == 0 {
		return errors.New("quote judge AI configuration is missing endpoints")
	}
	var lastErr error
	for _, ep := range endpoints {
		requestBody := chatCompletionRequest{
			Model: ep.Model,
			Messages: []chatMessage{{
				Role:    "user",
				Content: "Reply with OK.",
			}},
			MaxTokens: quoteJudgeHealthMaxTokens,
		}
		var response chatCompletionResponse
		if err := s.chatCompletion(ctx, apiKey, ep.APIURL, requestBody, &response); err != nil {
			lastErr = fmt.Errorf("AI quote judge health check failed for model %q on %s: %w", ep.Model, ep.APIURL, err)
			s.logf("AI quote judge health check endpoint failed model=%q endpoint=%q error=%v", ep.Model, ep.APIURL, err)
			continue
		}
		if len(response.Choices) == 0 {
			lastErr = fmt.Errorf("AI quote judge health check returned no choices for model %q on %s", ep.Model, ep.APIURL)
			s.logf("AI quote judge health check endpoint failed model=%q endpoint=%q error=no choices", ep.Model, ep.APIURL)
			continue
		}
		choice := response.Choices[0]
		content, err := chatResponseContent(choice.Message)
		if err != nil {
			s.logf("AI quote judge health check returned invalid content model=%q endpoint=%q choices=%d error=%v", ep.Model, ep.APIURL, len(response.Choices), err)
			lastErr = fmt.Errorf("AI quote judge health check returned invalid content for model %q on %s: %w", ep.Model, ep.APIURL, err)
			continue
		}
		if strings.TrimSpace(content) == "" {
			if chatResponseHasReasoning(choice.Message) {
				s.logf("AI quote judge health check accepted reasoning-only response model=%q endpoint=%q choices=%d", ep.Model, ep.APIURL, len(response.Choices))
				return nil
			}
			s.logf("AI quote judge health check returned empty content model=%q endpoint=%q choices=%d finish_reason=%q", ep.Model, ep.APIURL, len(response.Choices), choice.FinishReason)
			lastErr = fmt.Errorf("AI quote judge health check returned empty content for model %q on %s", ep.Model, ep.APIURL)
			continue
		}
		s.logf("AI quote judge health check passed model=%q endpoint=%q", ep.Model, ep.APIURL)
		return nil
	}
	return lastErr
}

func chatResponseHasReasoning(msg responseMessage) bool {
	for _, candidate := range []json.RawMessage{msg.Reasoning, msg.ReasoningContent} {
		if len(candidate) > 0 && string(candidate) != "null" && string(candidate) != `""` {
			return true
		}
	}
	return false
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
	requestBody := chatCompletionRequest{
		Model:       modelName,
		Temperature: 0,
		TopP:        1,
		MaxTokens:   512,
		Messages: []chatMessage{
			{Role: "system", Content: "You judge whether text is a self-contained quote of the day. Reject narrative excerpts, scene setting, plot exposition, erotic/sexual passages, crude or vulgar language, graphic trauma/substance abuse depictions, personal grievances/diary entries, dialogue fragments, and book/chapter excerpts even when attribution is present. Approve unusual but self-contained philosophical, literary, or insightful thoughts. Reply with JSON only: {\"approve\":true|false,\"reason\":\"short reason\"}. If genuinely unsure, approve."},
			{Role: "user", Content: prompt},
		},
	}
	var lastErr error
	for attempt := 1; attempt <= quoteJudgeMaxAttempts; attempt++ {
		var response chatCompletionResponse
		if err := s.chatCompletion(ctx, apiKey, baseURL, requestBody, &response); err != nil {
			_ = s.cacheRequestFailure(key, cacheNow())
			return quoteDecision{}, err
		}
		if len(response.Choices) == 0 {
			lastErr = errors.New("AI response did not include choices")
		} else if content, contentErr := chatResponseContent(response.Choices[0].Message); contentErr != nil {
			lastErr = contentErr
		} else if strings.TrimSpace(content) == "" {
			lastErr = errors.New("AI response content was empty")
			s.logf("quote judge: model %s attempt %d returned empty content finish_reason=%q", modelName, attempt, response.Choices[0].FinishReason)
		} else if decision, err := decodeQuoteDecision(content); err == nil {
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
			s.logf("quote judge: decode decision failed model=%q content=%q error=%v", modelName, content, err)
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

func (s *Service) chatCompletion(ctx context.Context, apiKey, baseURL string, payload any, out any) error {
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
			s.logf("AI chat completion transport failure model=%q endpoint=%q attempt=%d/%d error=%v", requestModel(payload), strings.TrimRight(baseURL, "/"), attempt, quoteJudgeMaxAttempts, err)
			lastErr = err
			continue
		}
		s.logf("AI chat completion response model=%q endpoint=%q attempt=%d/%d status=%d", requestModel(payload), strings.TrimRight(baseURL, "/"), attempt, quoteJudgeMaxAttempts, response.StatusCode)
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			status := response.StatusCode
			message, readErr := io.ReadAll(io.LimitReader(response.Body, 65536))
			response.Body.Close()
			lastErr = fmt.Errorf("AI chat completion: %s: %s", response.Status, strings.TrimSpace(string(message)))
			s.logf("AI chat completion HTTP failure model=%q endpoint=%q attempt=%d/%d status=%d body=%s", requestModel(payload), strings.TrimRight(baseURL, "/"), attempt, quoteJudgeMaxAttempts, status, strings.TrimSpace(string(message)))
			if readErr != nil {
				lastErr = fmt.Errorf("%w (reading error body: %v)", lastErr, readErr)
			}
			if !retryableQuoteJudgeStatus(status) {
				return lastErr
			}
			continue
		}
		rawBody, readErr := io.ReadAll(io.LimitReader(response.Body, 1048576))
		response.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("read AI response body: %w", readErr)
			s.logf("AI chat completion read failure model=%q endpoint=%q attempt=%d/%d error=%v", requestModel(payload), strings.TrimRight(baseURL, "/"), attempt, quoteJudgeMaxAttempts, readErr)
			continue
		}
		decodeErr := json.Unmarshal(rawBody, out)
		if decodeErr == nil {
			return nil
		}
		lastErr = fmt.Errorf("decode AI response: %w", decodeErr)
		s.logf("AI chat completion decode failure model=%q endpoint=%q attempt=%d/%d error=%v body=%s", requestModel(payload), strings.TrimRight(baseURL, "/"), attempt, quoteJudgeMaxAttempts, decodeErr, strings.TrimSpace(string(rawBody)))
	}
	s.logf("AI chat completion failed model=%q attempts=%d error=%v", requestModel(payload), quoteJudgeMaxAttempts, lastErr)
	return lastErr
}

func requestModel(payload any) string {
	if request, ok := payload.(chatCompletionRequest); ok {
		return request.Model
	}
	return "unknown"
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
		return quoteDecision{}, errors.New("AI response was empty")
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
		return quoteDecision{}, errors.New("AI response did not include an approval decision")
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
		decision.Reason = "quote rejected by AI judge"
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
	builder.WriteString("Reject narrative excerpts: scene setting, plot exposition, character description, erotic or sexual passages, crude/vulgar language, graphic depictions of substance abuse/trauma, personal grievance/diary entries, dialogue fragments, chapter/book excerpts, and text that needs surrounding context. Also reject filler, nonsense, duplicated boilerplate, and non-quote text.\n")
	builder.WriteString("A named author does not make story prose or personal anecdotes a quote. Judge the text itself. If genuinely unsure after these tests, approve. Return JSON only.\n\n")
	builder.WriteString("Calibration examples (follow these labels):\n")
	builder.WriteString("BAD — Brittany Comeaux, Deliverance: a narrative passage about the kingdom of Daldussa invading Cierith, murdering its king and queen, and their young daughter watching in horror.\n")
	builder.WriteString("BAD — Ashly Lorenzana, Speed Needles: \"My family was a mess, and in an act of utter desperation, I found myself smoking crack with my mom.\"\n")
	builder.WriteString("GOOD — Henry Havelock Ellis: \"What we call progress is the exchange of one nuisance for another nuisance.\"\n")
	builder.WriteString("GOOD — Sunday Adelaja: \"Tragically though, it is that same life that is often least treasured or valued by men who possess it.\"\n")
	builder.WriteString("BAD — Stormzy: \"It was my dream to come to Oxford and study political science.\"\n\n")
	fmt.Fprintf(&builder, "stream: %s\n", spec.ID)
	fmt.Fprintf(&builder, "title: %s\n", strings.TrimSpace(candidate.Title))
	fmt.Fprintf(&builder, "body:\n%s\n", strings.TrimSpace(candidate.Body))
	return builder.String()
}
