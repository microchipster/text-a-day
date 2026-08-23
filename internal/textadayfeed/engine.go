package textadayfeed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"textaday/internal/model"
)

const DefaultBaseURL = "https://www.itssauquet.com/pilot"
const summaryPromptVersion = 3
const textADayHeaderWidth = 42
const aiMaxAttempts = 3
const aiRetryDelay = 250 * time.Millisecond
const healthCheckMaxTokens = 128

const sourceEntryStartMarker = "--- SOURCE ENTRY ---"
const sourceEntryEndMarker = "--- END SOURCE ENTRY ---"

var errAIAPIKeyRequired = errors.New("text-a-day AI API key is required")
var errAIModelRequired = errors.New("text-a-day AI model is required")

type Options struct {
	APIKey string
	Model  string
	APIURL string
}

type Engine struct {
	cacheDir string
	db       *sql.DB
	client   *http.Client
	baseURL  string
	logger   *log.Logger
	apiKey   string
	model    string
	apiURL   string
}

type CacheRecord struct {
	DayKey     string    `json:"day_key"`
	SourceURL  string    `json:"source_url"`
	CachePath  string    `json:"cache_path"`
	FetchedAt  time.Time `json:"fetched_at"`
	HasResume  bool      `json:"has_resume"`
	Title      string    `json:"title"`
	Summary    string    `json:"summary"`
	UpdatedAt  time.Time `json:"updated_at"`
	CachedHTML bool      `json:"cached_html"`
}

type Document struct {
	DayKey               string            `json:"day_key"`
	SourceURL            string            `json:"source_url"`
	Fields               map[string]string `json:"fields"`
	Details              string            `json:"details"`
	Resume               string            `json:"resume"`
	Header               string            `json:"header"`
	Content              string            `json:"content"`
	Summary              string            `json:"summary"`
	SummaryPromptVersion int               `json:"summary_prompt_version"`
	Messages             []string          `json:"messages"`
	Cache                CacheRecord       `json:"cache"`
}

type Rendered struct {
	Document  Document
	Candidate model.Candidate
	Messages  []string
}

type cachedRow struct {
	DayKey    string
	SourceURL string
	CachePath string
	FetchedAt time.Time
	Title     string
	Summary   string
	HTML      string
	DocJSON   string
}

func New(cacheDir, baseURL string, opts Options, client *http.Client, logger *log.Logger) (*Engine, error) {
	if cacheDir == "" {
		cacheDir = filepath.Join("data", "text-a-day")
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if strings.TrimSpace(opts.APIKey) != "" && strings.TrimSpace(opts.APIURL) == "" {
		return nil, errors.New("AI API URL is required")
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(cacheDir, "cache.db")
	db, err := sql.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`create table if not exists cache (
		day_key text primary key,
		source_url text not null,
		cache_path text not null,
		fetched_at text not null,
		title text not null,
		summary text not null,
		html text not null,
		doc_json text not null
	)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`create table if not exists request_failures (
		request_key text primary key,
		retry_at text not null,
		failures integer not null
	)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`create table if not exists llm_cache (
		request_key text primary key,
		response text not null,
		created_at text not null
	)`); err != nil {
		db.Close()
		return nil, err
	}
	return &Engine{cacheDir: cacheDir, db: db, client: client, baseURL: baseURL, logger: logger, apiKey: strings.TrimSpace(opts.APIKey), model: strings.TrimSpace(opts.Model), apiURL: strings.TrimRight(strings.TrimSpace(opts.APIURL), "/")}, nil
}

func (e *Engine) Close() error {
	if e == nil || e.db == nil {
		return nil
	}
	return e.db.Close()
}

func (e *Engine) Inspect(ctx context.Context, day time.Time) (Rendered, error) {
	doc, err := e.Load(ctx, day)
	if err != nil {
		return Rendered{}, err
	}
	return e.Render(doc), nil
}

func (e *Engine) HealthCheck(ctx context.Context) error {
	if err := e.requireAIConfig(); err != nil {
		return err
	}
	requestBody := chatCompletionRequest{
		Model: e.model,
		Messages: []chatMessage{{
			Role:    "user",
			Content: "Reply with OK.",
		}},
		MaxTokens: healthCheckMaxTokens,
	}
	var response chatCompletionResponse
	if _, err := e.aiRequestWithCache(ctx, requestBody, &response, false); err != nil {
		return fmt.Errorf("AI health check failed for model %q: %w", e.model, err)
	}
	if len(response.Choices) == 0 {
		e.logf("AI health check returned no choices model=%q", e.model)
		return fmt.Errorf("AI health check returned no choices for model %q", e.model)
	}
	choice := response.Choices[0]
	content, err := responseContent(choice.Message)
	if err != nil {
		e.logf("AI health check returned invalid content model=%q choices=%d content_bytes=%d reasoning_bytes=%d reasoning_content_bytes=%d finish_reason=%q error=%v", e.model, len(response.Choices), len(choice.Message.Content), len(choice.Message.Reasoning), len(choice.Message.ReasoningContent), choice.FinishReason, err)
		return fmt.Errorf("AI health check returned invalid content for model %q: %w", e.model, err)
	}
	if strings.TrimSpace(content) == "" {
		if responseHasReasoning(choice.Message) {
			e.logf("AI health check accepted reasoning-only response model=%q choices=%d reasoning_bytes=%d reasoning_content_bytes=%d finish_reason=%q", e.model, len(response.Choices), len(choice.Message.Reasoning), len(choice.Message.ReasoningContent), choice.FinishReason)
			return nil
		}
		e.logf("AI health check returned empty content model=%q choices=%d content_bytes=%d reasoning_bytes=%d reasoning_content_bytes=%d finish_reason=%q", e.model, len(response.Choices), len(choice.Message.Content), len(choice.Message.Reasoning), len(choice.Message.ReasoningContent), choice.FinishReason)
		return fmt.Errorf("AI health check returned empty content for model %q", e.model)
	}
	return nil
}

func (e *Engine) Load(ctx context.Context, day time.Time) (Document, error) {
	if err := e.requireAIConfig(); err != nil {
		return Document{}, err
	}
	key := dayKey(day)
	cachePath := e.cachePath(day)
	if row, err := e.lookup(ctx, key); err == nil && row.HTML != "" && fileHasResume(row.HTML) {
		if doc, err := decodeDocument(row.DocJSON); err == nil {
			if err := e.finalizeDocument(ctx, &doc); err != nil {
				return Document{}, err
			}
			return doc, nil
		}
		if doc, err := ParseHTML(row.HTML, key, row.SourceURL); err == nil {
			if err := e.finalizeDocument(ctx, &doc); err != nil {
				return Document{}, err
			}
			return doc, nil
		}
	}
	if raw, err := os.ReadFile(cachePath); err == nil && fileHasResume(string(raw)) {
		doc, err := ParseHTML(string(raw), key, e.sourceURLFor(day))
		if err != nil {
			return Document{}, err
		}
		if err := e.finalizeDocument(ctx, &doc); err != nil {
			return Document{}, err
		}
		if err := e.save(ctx, cachePath, doc, string(raw)); err != nil {
			return Document{}, err
		}
		doc.Cache.CachePath = cachePath
		doc.Cache.CachedHTML = true
		return doc, nil
	}
	return e.Refresh(ctx, day)
}

func (e *Engine) Refresh(ctx context.Context, day time.Time) (Document, error) {
	if err := e.requireAIConfig(); err != nil {
		return Document{}, err
	}
	key := dayKey(day)
	cachePath := e.cachePath(day)
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return Document{}, err
	}
	fetchURL := e.sourceURLFor(day)
	if row, lookupErr := e.lookup(ctx, key); lookupErr == nil && row.SourceURL == fetchURL && row.HTML != "" && fileHasResume(row.HTML) {
		if doc, decodeErr := decodeDocument(row.DocJSON); decodeErr == nil {
			if finalizeErr := e.finalizeDocument(ctx, &doc); finalizeErr != nil {
				return Document{}, finalizeErr
			}
			return doc, nil
		}
	}
	blocked, err := e.webRequestBlocked(ctx, fetchURL)
	if err != nil {
		return Document{}, err
	}
	if blocked {
		return Document{}, fmt.Errorf("text-a-day fetch is in failure backoff")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return Document{}, err
	}
	resp, err := e.client.Do(request)
	if err != nil {
		_ = e.recordWebFailure(ctx, fetchURL)
		return Document{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = e.recordWebFailure(ctx, fetchURL)
		return Document{}, fmt.Errorf("fetch text-a-day: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		_ = e.recordWebFailure(ctx, fetchURL)
		return Document{}, err
	}
	raw := string(body)
	if !fileHasResume(raw) {
		_ = e.recordWebFailure(ctx, fetchURL)
		return Document{}, errors.New("fetched text-a-day page did not contain Resume")
	}
	if err := e.clearWebFailure(ctx, fetchURL); err != nil {
		return Document{}, err
	}
	if err := os.WriteFile(cachePath, body, 0o644); err != nil {
		return Document{}, err
	}
	doc, err := ParseHTML(raw, key, fetchURL)
	if err != nil {
		return Document{}, err
	}
	if err := e.finalizeDocument(ctx, &doc); err != nil {
		return Document{}, err
	}
	if err := e.save(ctx, cachePath, doc, raw); err != nil {
		return Document{}, err
	}
	doc.Cache.CachePath = cachePath
	doc.Cache.CachedHTML = true
	return doc, nil
}

func (e *Engine) CachedDays(ctx context.Context) ([]CacheRecord, error) {
	rows, err := e.db.QueryContext(ctx, `select day_key, source_url, cache_path, fetched_at, title, summary from cache order by day_key desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CacheRecord{}
	for rows.Next() {
		var rec CacheRecord
		var fetched string
		if err := rows.Scan(&rec.DayKey, &rec.SourceURL, &rec.CachePath, &fetched, &rec.Title, &rec.Summary); err != nil {
			return nil, err
		}
		rec.FetchedAt, _ = time.Parse(time.RFC3339Nano, fetched)
		rec.CachedHTML = true
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (e *Engine) Clear(ctx context.Context) error {
	if _, err := e.db.ExecContext(ctx, `delete from cache`); err != nil {
		return err
	}
	if _, err := e.db.ExecContext(ctx, `delete from llm_cache`); err != nil {
		return err
	}
	if _, err := e.db.ExecContext(ctx, `delete from request_failures`); err != nil {
		return err
	}
	entries, err := os.ReadDir(e.cacheDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "cache.db" || strings.HasPrefix(name, "cache.db.") {
			continue
		}
		if err := os.RemoveAll(filepath.Join(e.cacheDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) Render(doc Document) Rendered {
	messages := renderMessages(doc)
	doc.Messages = append([]string(nil), messages...)
	doc.Cache.Title = doc.Fields["title"]
	doc.Cache.Summary = doc.Summary
	itemID := doc.DayKey
	if itemID == "" {
		itemID = doc.Fields["id"]
	}
	if itemID == "" {
		itemID = doc.Fields["title"]
	}
	body := strings.Join(messages, "\n\n")
	return Rendered{
		Document: doc,
		Candidate: model.Candidate{
			SourceID: doc.SourceURL,
			ItemID:   itemID,
			Title:    doc.Fields["title"],
			Body:     body,
			Messages: messages,
			Weight:   1,
			Metadata: cloneStrings(doc.Fields),
		},
		Messages: messages,
	}
}

func (e *Engine) cachePath(day time.Time) string {
	return filepath.Join(e.cacheDir, yearMonth(day), fmt.Sprintf("%02d.html", day.Day()))
}

func (e *Engine) sourceURLFor(day time.Time) string {
	values := url.Values{}
	values.Set("random", "0981844723")
	values.Set("newPilotSession", "true")
	values.Set("service", "fetchText")
	values.Set("applicationId", "2")
	values.Set("day", day.Format("0102"))
	base, err := url.Parse(e.baseURL)
	if err != nil {
		return e.baseURL + "?" + values.Encode()
	}
	base.RawQuery = values.Encode()
	return base.String()
}

func (e *Engine) save(ctx context.Context, cachePath string, doc Document, raw string) error {
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return err
	}
	doc.Cache.CachePath = cachePath
	doc.Cache.CachedHTML = true
	doc.Cache.FetchedAt = time.Now().UTC()
	docJSON, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	_, err = e.db.ExecContext(ctx, `insert into cache(day_key, source_url, cache_path, fetched_at, title, summary, html, doc_json)
		values(?, ?, ?, ?, ?, ?, ?, ?)
		on conflict(day_key) do update set
			source_url=excluded.source_url,
			cache_path=excluded.cache_path,
			fetched_at=excluded.fetched_at,
			title=excluded.title,
			summary=excluded.summary,
			html=excluded.html,
			doc_json=excluded.doc_json`, doc.DayKey, doc.SourceURL, cachePath, time.Now().UTC().Format(time.RFC3339Nano), doc.Fields["title"], doc.Summary, raw, string(docJSON))
	return err
}

func (e *Engine) lookup(ctx context.Context, dayKey string) (cachedRow, error) {
	var row cachedRow
	var fetched string
	err := e.db.QueryRowContext(ctx, `select day_key, source_url, cache_path, fetched_at, title, summary, html, doc_json from cache where day_key = ?`, dayKey).
		Scan(&row.DayKey, &row.SourceURL, &row.CachePath, &fetched, &row.Title, &row.Summary, &row.HTML, &row.DocJSON)
	if err != nil {
		return cachedRow{}, err
	}
	row.FetchedAt, _ = time.Parse(time.RFC3339Nano, fetched)
	return row, nil
}

func (e *Engine) webRequestBlocked(ctx context.Context, key string) (bool, error) {
	var retryAt string
	err := e.db.QueryRowContext(ctx, `select retry_at from request_failures where request_key = ?`, key).Scan(&retryAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	at, err := time.Parse(time.RFC3339Nano, retryAt)
	if err != nil {
		return false, nil
	}
	return time.Now().UTC().Before(at), nil
}

func (e *Engine) recordWebFailure(ctx context.Context, key string) error {
	var failures int
	err := e.db.QueryRowContext(ctx, `select failures from request_failures where request_key = ?`, key).Scan(&failures)
	if errors.Is(err, sql.ErrNoRows) {
		failures = 0
	} else if err != nil {
		return err
	}
	failures++
	shift := failures
	if shift > 5 {
		shift = 5
	}
	retryAt := time.Now().UTC().Add(time.Minute * time.Duration(1<<shift)).Format(time.RFC3339Nano)
	_, err = e.db.ExecContext(ctx, `insert into request_failures(request_key, retry_at, failures) values(?, ?, ?) on conflict(request_key) do update set retry_at=excluded.retry_at, failures=excluded.failures`, key, retryAt, failures)
	return err
}

func (e *Engine) clearWebFailure(ctx context.Context, key string) error {
	_, err := e.db.ExecContext(ctx, `delete from request_failures where request_key = ?`, key)
	return err
}

func ParseHTML(raw, dayKey, sourceURL string) (Document, error) {
	inner := outputBlock(raw)
	if inner == "" {
		return Document{}, errors.New("text-a-day page did not contain an output block")
	}
	doc := Document{DayKey: dayKey, SourceURL: sourceURL, Fields: map[string]string{}}
	for _, field := range orderedFields() {
		if value := extractTag(inner, field); value != "" {
			doc.Fields[field] = value
		}
	}
	if doc.Fields["id"] == "" {
		doc.Fields["id"] = dayKey
	}
	doc.Details = buildDetails(doc.Fields)
	doc.Resume = strings.TrimSpace(doc.Fields["resume"])
	doc.Header = strings.TrimSpace(doc.Fields["header"])
	doc.Content = strings.TrimSpace(doc.Fields["content"])
	doc.Cache = CacheRecord{
		DayKey:    dayKey,
		SourceURL: sourceURL,
		CachePath: "",
		FetchedAt: time.Now().UTC(),
		HasResume: doc.Fields["resume"] != "",
		Title:     doc.Fields["title"],
		Summary:   "",
	}
	return doc, nil
}

func (e *Engine) finalizeDocument(ctx context.Context, doc *Document) error {
	if doc == nil {
		return nil
	}
	if strings.TrimSpace(doc.Summary) != "" && doc.SummaryPromptVersion == summaryPromptVersion {
		return nil
	}
	title := doc.Fields["title"]
	e.logf("textaday: generating AI summary for document %q (day=%s, model=%s)", title, doc.DayKey, e.model)
	start := time.Now()
	summary, err := e.generateSummary(ctx, *doc)
	if err != nil {
		e.logf("textaday: generate AI summary failed in %v: %v", time.Since(start), err)
		return fmt.Errorf("generate Text A Day summary: %w", err)
	}
	e.logf("textaday: generated AI summary for %q in %v (%d chars)", title, time.Since(start), len(summary))
	doc.Summary = summary
	doc.SummaryPromptVersion = summaryPromptVersion
	doc.Cache.Summary = doc.Summary
	return nil
}

func (e *Engine) generateSummary(ctx context.Context, doc Document) (string, error) {
	if err := e.requireAIConfig(); err != nil {
		return "", err
	}
	return e.summarizeViaAI(ctx, doc)
}

func (e *Engine) requireAIConfig() error {
	if strings.TrimSpace(e.apiKey) == "" {
		return errAIAPIKeyRequired
	}
	if strings.TrimSpace(e.model) == "" {
		return errAIModelRequired
	}
	if strings.TrimSpace(e.apiURL) == "" {
		return errors.New("text-a-day AI API URL is required")
	}
	return nil
}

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

func responseContent(msg responseMessage) (string, error) {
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

func responseHasReasoning(msg responseMessage) bool {
	for _, candidate := range []json.RawMessage{msg.Reasoning, msg.ReasoningContent} {
		if len(candidate) > 0 && string(candidate) != "null" && string(candidate) != `""` {
			return true
		}
	}
	return false
}

func (e *Engine) summarizeViaAI(ctx context.Context, doc Document) (string, error) {
	requestBody := chatCompletionRequest{
		Model:     e.model,
		MaxTokens: 512,
		Messages: []chatMessage{
			{Role: "system", Content: "You are a graduate-level English professor writing a short companion note for a daily text. Analyze only the source entry supplied by the user. Never invent or import text, names, scenes, facts, or context from another work. Return one short paragraph of plain text. Explain literary meaning and old-fashioned or poetic language for an educated non-specialist. Preserve intelligence and educational value; clarify and contextualize rather than repeat the source. Include an obvious useful lesson or fact only when directly relevant. Do not use quotation marks, headings, bullets, metadata, or a preamble. Keep it short, lively, and suitable for a large chat room. Never repeat, quote, or restate the instructions or the source entry."},
			{Role: "user", Content: aiPrompt(doc)},
		},
	}
	var response chatCompletionResponse
	if _, err := e.aiRequest(ctx, requestBody, &response); err != nil {
		return "", fmt.Errorf("model %s: %w", e.model, err)
	}
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("model %s: AI response did not include choices", e.model)
	}
	summary, err := responseContent(response.Choices[0].Message)
	if err != nil {
		return "", fmt.Errorf("model %s: AI response content is invalid: %w", e.model, err)
	}
	summary = strings.TrimSpace(summary)
	summary = strings.Trim(summary, "\"`")
	if summary == "" {
		return "", fmt.Errorf("model %s: AI response was empty", e.model)
	}
	clean := cleanSummary(summary)
	if strings.TrimSpace(clean) == "" {
		return "", fmt.Errorf("model %s: AI response contained only the prompt or source entry", e.model)
	}
	return clean, nil
}

func cleanSummary(raw string) string {
	cleaned := strings.TrimSpace(raw)
	entryEnd := strings.LastIndex(cleaned, sourceEntryEndMarker)
	if entryEnd >= 0 {
		if previous := strings.LastIndex(cleaned[:entryEnd], sourceEntryStartMarker); previous >= 0 {
			cleaned = cleaned[entryEnd+len(sourceEntryEndMarker):]
		}
	}
	for _, marker := range []string{
		"Write the companion summary for this Text A Day entry.",
		"Follow all instructions exactly and use only the source data between the delimiters.",
		"Here is the companion summary:",
		"The companion summary is:",
		"AI Summary:",
		"Companion summary:",
		"Companion note:",
		"Summary:",
	} {
		for {
			idx := strings.Index(cleaned, marker)
			if idx < 0 {
				break
			}
			cleaned = cleaned[:idx] + cleaned[idx+len(marker):]
		}
	}
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	return strings.TrimSpace(cleaned)
}

func aiPrompt(doc Document) string {
	fields := cloneStrings(doc.Fields)
	if fields == nil {
		fields = map[string]string{}
	}
	payload := map[string]any{
		"day_key": doc.DayKey,
		"fields":  fields,
	}
	data, _ := json.MarshalIndent(payload, "", "  ")
	return "Write the companion summary for this Text A Day entry. Follow all instructions exactly and use only the source data between the delimiters. Output only the companion summary text, with nothing else.\n\n" + sourceEntryStartMarker + "\n" + string(data) + "\n" + sourceEntryEndMarker
}

func (e *Engine) aiRequest(ctx context.Context, payload any, out any) (*http.Response, error) {
	return e.aiRequestWithCache(ctx, payload, out, true)
}

func (e *Engine) aiRequestWithCache(ctx context.Context, payload any, out any, useCache bool) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	requestHash := sha256.Sum256(append([]byte(e.apiURL+"\x00"+e.apiKey+"\x00"), body...))
	requestKey := fmt.Sprintf("llm:%x", requestHash[:])
	e.logf("AI request model=%q cache=%t", e.model, useCache)
	if useCache {
		if blocked, blockErr := e.webRequestBlocked(ctx, requestKey); blockErr != nil {
			return nil, blockErr
		} else if blocked {
			e.logf("AI request blocked by failure backoff model=%q", e.model)
			return nil, errors.New("AI request is in failure backoff")
		}
		var cachedResponse string
		if cacheErr := e.db.QueryRowContext(ctx, `select response from llm_cache where request_key = ?`, requestKey).Scan(&cachedResponse); cacheErr == nil {
			if err := json.Unmarshal([]byte(cachedResponse), out); err != nil {
				return nil, fmt.Errorf("decode cached AI response: %w", err)
			}
			e.logf("AI cache hit model=%q", e.model)
			return nil, nil
		} else if !errors.Is(cacheErr, sql.ErrNoRows) {
			return nil, cacheErr
		}
	}
	var lastErr error
	for attempt := 1; attempt <= aiMaxAttempts; attempt++ {
		if attempt > 1 {
			if err := waitForAIRetry(ctx, attempt); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.apiURL+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("HTTP-Referer", "https://github.com/textaday/textaday")
		req.Header.Set("X-Title", "textaday")
		resp, err := e.client.Do(req)
		if err != nil {
			e.logf("AI request transport failure model=%q attempt=%d/%d error=%v", e.model, attempt, aiMaxAttempts, err)
			lastErr = err
			continue
		}
		e.logf("AI response model=%q attempt=%d/%d status=%d", e.model, attempt, aiMaxAttempts, resp.StatusCode)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			status := resp.StatusCode
			message, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			lastErr = fmt.Errorf("AI chat completion: %s: %s", resp.Status, strings.TrimSpace(string(message)))
			e.logf("AI request HTTP failure model=%q attempt=%d/%d status=%d body_bytes=%d", e.model, attempt, aiMaxAttempts, status, len(message))
			if readErr != nil {
				lastErr = fmt.Errorf("%w (reading error body: %v)", lastErr, readErr)
			}
			if !retryableAIStatus(status) {
				if useCache {
					_ = e.recordWebFailure(ctx, requestKey)
				}
				return nil, lastErr
			}
			continue
		}
		responseBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr == nil {
			decodeErr := json.Unmarshal(responseBody, out)
			if decodeErr == nil {
				if useCache {
					if _, cacheErr := e.db.ExecContext(ctx, `insert into llm_cache(request_key, response, created_at) values(?, ?, ?) on conflict(request_key) do nothing`, requestKey, string(responseBody), time.Now().UTC().Format(time.RFC3339Nano)); cacheErr != nil {
						return nil, cacheErr
					}
					_ = e.clearWebFailure(ctx, requestKey)
				}
				return resp, nil
			}
			lastErr = fmt.Errorf("decode AI response: %w", decodeErr)
			e.logf("AI response decode failure model=%q attempt=%d/%d body_bytes=%d error=%v", e.model, attempt, aiMaxAttempts, len(responseBody), decodeErr)
		} else {
			lastErr = fmt.Errorf("read AI response: %w", readErr)
		}
	}
	if useCache {
		_ = e.recordWebFailure(ctx, requestKey)
	}
	e.logf("AI request failed model=%q attempts=%d error=%v", e.model, aiMaxAttempts, lastErr)
	return nil, lastErr
}

func (e *Engine) logf(format string, args ...any) {
	if e.logger != nil {
		e.logger.Printf(format, args...)
	}
}

func retryableAIStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= 500
}

func waitForAIRetry(ctx context.Context, attempt int) error {
	delay := aiRetryDelay * time.Duration(1<<(attempt-2))
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func buildDetails(fields map[string]string) string {
	labels := []string{"moddate", "day", "author", "period", "birth", "death", "lang", "category", "title", "origin", "publishday"}
	lines := make([]string, 0, len(labels))
	for _, key := range labels {
		if value := fields[key]; value != "" {
			lines = append(lines, fmt.Sprintf("%s: %s", titleLabel(key), value))
		}
	}
	return strings.Join(lines, "\n")
}

func renderMessages(doc Document) []string {
	parts := []struct{ label, body string }{
		{"Details", doc.Details},
		{"Resume", doc.Resume},
		{"Header", doc.Header},
		{"Content", doc.Content},
		{"AI Summary", doc.Summary},
	}
	messages := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part.body) == "" {
			continue
		}
		message := fmt.Sprintf("%s\n\n%s", sectionHeader(part.label), strings.TrimSpace(part.body))
		messages = append(messages, message)
	}
	return messages
}

func sectionHeader(label string) string {
	remaining := textADayHeaderWidth - len(label) - 2
	if remaining < 2 {
		return label
	}
	left := remaining / 2
	right := remaining - left
	return strings.Repeat("-", left) + " " + label + " " + strings.Repeat("-", right)
}

func outputBlock(raw string) string {
	start := strings.Index(strings.ToLower(raw), "<output")
	if start < 0 {
		return ""
	}
	innerStart := strings.Index(raw[start:], ">")
	if innerStart < 0 {
		return ""
	}
	innerStart += start + 1
	end := strings.LastIndex(strings.ToLower(raw), "</output>")
	if end < 0 || end <= innerStart {
		return ""
	}
	return raw[innerStart:end]
}

func extractTag(raw, tag string) string {
	open := "<" + tag + ">"
	close := "</" + tag + ">"
	start := strings.Index(strings.ToLower(raw), strings.ToLower(open))
	if start < 0 {
		return ""
	}
	start += len(open)
	end := strings.Index(strings.ToLower(raw[start:]), strings.ToLower(close))
	if end < 0 {
		return ""
	}
	return cleanText(raw[start : start+end])
}

func cleanText(raw string) string {
	text := html.UnescapeString(raw)
	text = strings.ReplaceAll(text, "\r", "")
	text = stripTags(text)
	text = strings.Join(strings.Fields(text), " ")
	return strings.TrimSpace(text)
}

func stripTags(raw string) string {
	var buf bytes.Buffer
	inTag := false
	for _, r := range raw {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				buf.WriteRune(r)
			}
		}
	}
	return buf.String()
}

func orderedFields() []string {
	return []string{"id", "moddate", "day", "author", "period", "birth", "death", "lang", "category", "title", "origin", "publishday", "resume", "header", "content"}
}

func cloneStrings(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func titleLabel(key string) string {
	key = strings.ReplaceAll(key, "_", " ")
	parts := strings.Fields(key)
	for i, part := range parts {
		if len(part) == 0 {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
	}
	return strings.Join(parts, " ")
}

func decodeDocument(raw string) (Document, error) {
	var doc Document
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return Document{}, err
	}
	if doc.Fields == nil {
		doc.Fields = map[string]string{}
	}
	return doc, nil
}

func sqliteDSN(path string) string {
	return "file:" + filepath.ToSlash(path) + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
}

func yearMonth(day time.Time) string {
	return filepath.Join(fmt.Sprintf("%04d", day.Year()), fmt.Sprintf("%02d", int(day.Month())))
}

func dayKey(day time.Time) string {
	return day.UTC().Format("2006-01-02")
}

func fileHasResume(raw string) bool {
	return strings.Contains(strings.ToLower(raw), "resume")
}
