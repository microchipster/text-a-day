// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestArchiveQuoteAndCandidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TABLE posts (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 stream_id TEXT NOT NULL,
 posted_at TEXT NOT NULL,
 item_id TEXT NOT NULL,
 title TEXT NOT NULL DEFAULT '',
 body TEXT NOT NULL DEFAULT '',
 messages_json TEXT NOT NULL DEFAULT '[]',
 metadata_json TEXT NOT NULL DEFAULT '{}',
 source TEXT NOT NULL,
 source_ref TEXT NOT NULL DEFAULT '',
 content_fingerprint TEXT NOT NULL,
 quote_key TEXT NOT NULL DEFAULT '',
 UNIQUE(stream_id, posted_at, content_fingerprint)
);
INSERT INTO posts (stream_id, posted_at, item_id, title, body, source, content_fingerprint, quote_key)
VALUES ('quote-of-the-day', '2020-01-01T09:15:00Z', 'q1', 'Voltaire', 'body', 'test', 'fp1', 'each player must accept the cards|voltaire');
INSERT INTO posts (stream_id, posted_at, item_id, title, body, source, content_fingerprint)
VALUES ('text-a-day', '2020-01-01T09:00:00Z', 't1', 'Title', 'Body', 'test', 'fp2');
`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	posted, err := store.HasQuote(context.Background(), "Each player must accept the cards", "Voltaire")
	if err != nil || !posted {
		t.Fatalf("HasQuote = %v, %v; want true", posted, err)
	}
	posted, err = store.HasQuote(context.Background(), "Unposted", "Nobody")
	if err != nil || posted {
		t.Fatalf("HasQuote unknown = %v, %v; want false", posted, err)
	}
	candidates, err := store.Candidates(context.Background(), "text-a-day", time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), 10)
	if err != nil || len(candidates) != 1 || candidates[0].ItemID != "t1" {
		t.Fatalf("Candidates = %+v, %v", candidates, err)
	}
	candidates, err = store.Candidates(context.Background(), "text-a-day", time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC), 10)
	if err != nil || len(candidates) != 0 {
		t.Fatalf("Candidates fresh cutoff = %+v, %v", candidates, err)
	}
}
