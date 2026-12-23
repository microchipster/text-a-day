// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"textaday/internal/model"
)

// LoadGutenbergPool reads the offline Project Gutenberg passage pool used as
// an emergency fallback for the Text-a-Day stream.
func LoadGutenbergPool(ctx context.Context, path string) ([]model.Candidate, error) {
	poolPath := strings.TrimSpace(path)
	if poolPath == "" {
		return nil, fmt.Errorf("gutenberg pool path is empty")
	}
	db, err := sql.Open("sqlite", poolPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, title, author, COALESCE(year, 0), gutenberg_id, text, source_url FROM passages ORDER BY score DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Candidate
	for rows.Next() {
		var id, title, author, text, sourceURL string
		var year, gutenbergID int
		if err := rows.Scan(&id, &title, &author, &year, &gutenbergID, &text, &sourceURL); err != nil {
			return nil, err
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		attribution := strings.TrimSpace(author)
		if strings.TrimSpace(title) != "" {
			if attribution != "" {
				attribution += ", "
			}
			attribution += strings.TrimSpace(title)
		}
		if year > 0 {
			attribution += fmt.Sprintf(" (%d)", year)
		}
		body := text + "\n\n— " + attribution
		if gutenbergID > 0 {
			body += fmt.Sprintf("\nProject Gutenberg eBook #%d", gutenbergID)
		}
		metadata := map[string]string{
			"author":       strings.TrimSpace(author),
			"work":         strings.TrimSpace(title),
			"origin":       "Project Gutenberg",
			"source_url":   strings.TrimSpace(sourceURL),
			"gutenberg_id": fmt.Sprintf("%d", gutenbergID),
		}
		if year > 0 {
			metadata["year"] = fmt.Sprintf("%d", year)
		}
		out = append(out, model.Candidate{
			SourceID: "gutenberg-pool",
			ItemID:   id,
			Title:    strings.TrimSpace(title),
			Body:     body,
			Weight:   1,
			Metadata: metadata,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("gutenberg pool has no passages")
	}
	return out, nil
}
