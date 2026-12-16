// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"strings"

	"textaday/internal/model"
)

//go:embed seed_quotes.json
var seedQuoteFS embed.FS

// QuoteDBSource reads the vetted quote corpus. Every approved quote is always
// offered; the service layer decides which one to show and records history in
// its own store, so the corpus file can stay read-only.
type QuoteDBSource struct {
	Spec model.SourceSpec
}

func (q *QuoteDBSource) Describe() string { return q.Spec.Kind }

type quoteDBRow struct {
	ID        string  `json:"id"`
	Quote     string  `json:"quote"`
	Author    string  `json:"author"`
	Work      string  `json:"work"`
	Year      int     `json:"year"`
	Locator   string  `json:"locator"`
	Tags      string  `json:"tags"`
	SourceURL string  `json:"source_url"`
	Origin    string  `json:"origin"`
	Score     float64 `json:"score"`
}

func (q *QuoteDBSource) Candidates(ctx context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	path := strings.TrimSpace(q.Spec.Path)
	var (
		rows []quoteDBRow
		err  error
	)
	if path != "" {
		rows, err = loadQuoteDB(ctx, path)
		if err != nil {
			rows = nil
		}
	}
	if len(rows) == 0 {
		rows, err = loadSeedQuotes()
		if err != nil {
			return nil, state, fmt.Errorf("quote db source: %w", err)
		}
	}
	items := make([]model.Candidate, 0, len(rows))
	for _, row := range rows {
		quote := strings.TrimSpace(row.Quote)
		author := strings.TrimSpace(row.Author)
		if !validQuoteAttribution(quote, author) {
			continue
		}
		metadata := map[string]string{
			"author":     author,
			"quote":      quote,
			"work":       strings.TrimSpace(row.Work),
			"tags":       strings.TrimSpace(row.Tags),
			"origin":     strings.TrimSpace(row.Origin),
			"source_url": strings.TrimSpace(row.SourceURL),
			"locator":    strings.TrimSpace(row.Locator),
		}
		if row.Year > 0 {
			metadata["year"] = fmt.Sprintf("%d", row.Year)
		}
		if row.Score > 0 {
			metadata["score"] = fmt.Sprintf("%.2f", row.Score)
		}
		items = append(items, model.Candidate{
			SourceID: q.Spec.Path,
			ItemID:   row.ID,
			Title:    author,
			Body:     formatQuoteDBBody(quote, author, row.Work, row.Year),
			Weight:   quoteDBWeight(row.Score),
			Metadata: metadata,
		})
	}
	if len(items) == 0 {
		return nil, state, fmt.Errorf("quote db source has no usable quotes")
	}
	return items, state, nil
}

func quoteDBWeight(score float64) float64 {
	if score < 3 {
		score = 3
	}
	w := (score - 2) * (score - 2)
	if w < 1 {
		w = 1
	}
	return w
}

func formatQuoteDBBody(quote, author string, work string, year int) string {
	attribution := author
	if work != "" && !strings.EqualFold(strings.TrimSpace(work), strings.TrimSpace(author)) {
		attribution += ", " + strings.TrimSpace(work)
	}
	if year > 0 {
		attribution += fmt.Sprintf(" (%d)", year)
	}
	return "“" + quote + "”\n\n— " + attribution
}

func loadQuoteDB(ctx context.Context, path string) ([]quoteDBRow, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, quote, author, COALESCE(work, ''), COALESCE(year, 0), COALESCE(locator, ''), COALESCE(tags, ''), COALESCE(source_url, ''), COALESCE(origin, ''), COALESCE(score, 3) FROM quotes WHERE status = 'approved'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []quoteDBRow
	for rows.Next() {
		var row quoteDBRow
		if err := rows.Scan(&row.ID, &row.Quote, &row.Author, &row.Work, &row.Year, &row.Locator, &row.Tags, &row.SourceURL, &row.Origin, &row.Score); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func loadSeedQuotes() ([]quoteDBRow, error) {
	raw, err := seedQuoteFS.ReadFile("seed_quotes.json")
	if err != nil {
		return nil, err
	}
	var rows []quoteDBRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
