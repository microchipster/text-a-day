// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"textaday/internal/model"
)

type HTMLSource struct {
	Spec model.SourceSpec
}

func (h *HTMLSource) Describe() string { return "html" }

func (h *HTMLSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if h.Spec.Path == "" {
		return nil, state, fmt.Errorf("html source missing path")
	}
	raw, err := os.ReadFile(h.Spec.Path)
	if err != nil {
		return nil, state, err
	}
	page := parseHTML(string(raw))
	body := strings.TrimSpace(page.Body)
	if body == "" {
		body = strings.TrimSpace(page.Text)
	}
	if body == "" {
		return nil, state, fmt.Errorf("html source %s has no readable body", h.Spec.Path)
	}
	messages := []string{}
	if page.Details != "" {
		messages = append(messages, page.Details)
	}
	if page.Resume != "" {
		messages = append(messages, page.Resume)
	}
	if body != "" {
		messages = append(messages, body)
	}
	if page.Summary != "" {
		messages = append(messages, page.Summary)
	}
	candidate := model.Candidate{
		SourceID: h.Spec.Path,
		ItemID:   page.ID,
		Title:    page.Title,
		Body:     strings.Join(messages, "\n\n"),
		Messages: messages,
		Weight:   1 + h.Spec.WeightBias,
		Metadata: map[string]string{"title": page.Title, "id": page.ID},
	}
	if candidate.ItemID == "" {
		candidate.ItemID = h.Spec.Path
	}
	return []model.Candidate{candidate}, state, nil
}

type htmlPage struct {
	ID      string
	Title   string
	Details string
	Resume  string
	Body    string
	Summary string
	Text    string
}

var (
	titleRe  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	bodyRe   = regexp.MustCompile(`(?is)<(?:output|article|body)[^>]*>(.*?)</(?:output|article|body)>`)
	stripTag = regexp.MustCompile(`(?is)<[^>]+>`)
	paraRe   = regexp.MustCompile(`(?is)<p[^>]*>(.*?)</p>`)
	metaRe   = regexp.MustCompile(`(?is)<meta[^>]+(?:name|property)=["']?([^"' >]+)["']?[^>]+content=["']?([^"'>]+)["']?[^>]*>`)
)

func parseHTML(raw string) htmlPage {
	page := htmlPage{}
	if match := titleRe.FindStringSubmatch(raw); len(match) == 2 {
		page.Title = cleanHTML(match[1])
	}
	if match := bodyRe.FindStringSubmatch(raw); len(match) == 2 {
		page.Body = cleanHTML(match[1])
	}
	if page.Body == "" {
		page.Body = cleanHTML(raw)
	}
	if matches := paraRe.FindAllStringSubmatch(raw, -1); len(matches) > 0 {
		parts := make([]string, 0, len(matches))
		for _, match := range matches {
			if len(match) == 2 {
				text := cleanHTML(match[1])
				if text != "" {
					parts = append(parts, text)
				}
			}
		}
		if len(parts) > 0 {
			page.Resume = strings.Join(parts[:min(2, len(parts))], "\n\n")
		}
	}
	page.Text = cleanHTML(raw)
	if matches := metaRe.FindAllStringSubmatch(raw, -1); len(matches) > 0 {
		parts := make([]string, 0, len(matches))
		for _, match := range matches {
			if len(match) == 3 {
				parts = append(parts, strings.TrimSpace(match[1])+": "+strings.TrimSpace(match[2]))
			}
		}
		page.Details = strings.Join(parts, "\n")
	}
	page.Summary = firstSentence(page.Text)
	page.ID = page.Title
	return page
}

func cleanHTML(raw string) string {
	text := stripTag.ReplaceAllString(raw, " ")
	text = strings.ReplaceAll(text, "&nbsp;", " ")
	text = strings.ReplaceAll(text, "&amp;", "&")
	text = strings.Join(strings.Fields(text), " ")
	return strings.TrimSpace(text)
}

func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for i, r := range text {
		if r == '.' || r == '!' || r == '?' {
			if i > 40 {
				return strings.TrimSpace(text[:i+1])
			}
		}
	}
	if len(text) > 240 {
		return text[:240] + "..."
	}
	return text
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
