// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"textaday/internal/model"
)

// Store is the read-only local archive of historical bot posts imported by the
// offline archive-import tool. The bot never ingests user room traffic here.
type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("archive path is required")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// NormalizeQuoteKey matches the quote_key stored by tools/archive-import.
func NormalizeQuoteKey(quote, author string) string {
	return normalizeText(quote) + "|" + normalizeText(author)
}

func normalizeText(value string) string {
	var builder strings.Builder
	space := false
	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && builder.Len() > 0 {
				builder.WriteByte(' ')
			}
			builder.WriteRune(r)
			space = false
		} else if builder.Len() > 0 {
			space = true
		}
	}
	return builder.String()
}

// HasQuote reports whether a quote with the same normalized text/author has
// ever been posted by this bot according to the historical archive.
func (s *Store) HasQuote(ctx context.Context, quote, author string) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	key := NormalizeQuoteKey(quote, author)
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM posts WHERE stream_id = 'quote-of-the-day' AND quote_key = ? LIMIT 1`, key).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Candidates returns historical bot posts for streamID that are at least as old
// as before, newest eligible first. Recent selections are filtered by the
// caller because replay state lives in the bot's own store.
func (s *Store) Candidates(ctx context.Context, streamID string, before time.Time, limit int) ([]model.Candidate, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("archive is not open")
	}
	if limit <= 0 {
		limit = 128
	}
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, posted_at, title, body, COALESCE(messages_json, '[]'), COALESCE(metadata_json, '{}'), COALESCE(source, ''), COALESCE(source_ref, '') FROM posts WHERE stream_id = ? ORDER BY posted_at DESC`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Candidate, 0, limit)
	for rows.Next() {
		var itemID, postedAt, title, body, messagesJSON, metadataJSON, source, sourceRef string
		if err := rows.Scan(&itemID, &postedAt, &title, &body, &messagesJSON, &metadataJSON, &source, &sourceRef); err != nil {
			return nil, err
		}
		posted, err := time.Parse(time.RFC3339Nano, postedAt)
		if err != nil || posted.After(before) {
			continue
		}
		var messages []string
		_ = json.Unmarshal([]byte(messagesJSON), &messages)
		metadata := map[string]string{}
		_ = json.Unmarshal([]byte(metadataJSON), &metadata)
		metadata["archive_replay"] = "true"
		metadata["archive_posted_at"] = posted.UTC().Format(time.RFC3339)
		if source != "" {
			metadata["archive_source"] = source
		}
		out = append(out, model.Candidate{
			StreamID: streamID,
			SourceID: "archive",
			ItemID:   itemID,
			Title:    title,
			Body:     body,
			Messages: messages,
			Weight:   1,
			Metadata: metadata,
		})
		if len(out) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
