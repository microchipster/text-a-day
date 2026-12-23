package feeds

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadGutenbergPool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pool.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE passages (id TEXT, title TEXT, author TEXT, year INTEGER, gutenberg_id INTEGER, text TEXT, source_url TEXT, score REAL); INSERT INTO passages VALUES ('p1','Pride and Prejudice','Jane Austen',1813,1342,'It is a truth universally acknowledged.','https://www.gutenberg.org/ebooks/1342',1.0)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	candidates, err := LoadGutenbergPool(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].ItemID != "p1" {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}
	if !strings.Contains(candidates[0].Body, "Jane Austen, Pride and Prejudice (1813)") || !strings.Contains(candidates[0].Body, "#1342") {
		t.Fatalf("unexpected body: %q", candidates[0].Body)
	}
}
