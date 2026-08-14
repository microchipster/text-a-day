package config

import (
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestSaveLoadPreservesPinnedRoomID(t *testing.T) {
	cfg := Default()
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModel = "test-model"
	cfg.TextADayAIURL = "https://ai.example.com/v1"
	cfg.Streams[1].Source.Path = "quotes.csv"
	cfg.Streams[0].Room.RoomID = "!pinned:example.com"
	path := filepath.Join(t.TempDir(), "textaday.json")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := cfg.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded.Streams[0].Room.RoomID; got != "!pinned:example.com" {
		t.Fatalf("unexpected room id %q", got)
	}
	if loaded.Streams[0].Kind != model.StreamKindPublic {
		t.Fatalf("unexpected kind: %s", loaded.Streams[0].Kind)
	}
}

func TestDefaultUsesCanonicalLocalPaths(t *testing.T) {
	cfg := Default()
	configDir := DefaultConfigDir()
	if cfg.DataDir != filepath.Join(configDir, "data") {
		t.Fatalf("unexpected default data directory %q", cfg.DataDir)
	}
	for _, stream := range cfg.Streams {
		if stream.ID == "quote-of-the-day" && stream.Source.Path != filepath.Join(configDir, "quotes.csv") {
			t.Fatalf("unexpected quote path %q", stream.Source.Path)
		}
		if stream.ID == "word-of-the-day" {
			if stream.Source.Path != filepath.Join(configDir, "vocab.csv") || stream.Source.DictionaryPath != filepath.Join(configDir, "dictionary.db") || stream.Source.HistogramPath != filepath.Join(configDir, "word_histogram.csv") {
				t.Fatalf("word stream is not wired to canonical local paths: %+v", stream.Source)
			}
			return
		}
	}
	t.Fatal("default word stream missing")
}

func TestValidateRequiresFullMatrixAdminIDs(t *testing.T) {
	cfg := Default()
	cfg.MatrixHomeserver = "https://matrix.example.com"
	cfg.MatrixAccessToken = "token"
	cfg.MatrixUserID = "@textaday:example.com"
	cfg.MatrixCryptoPickleKey = "pickle-key"
	cfg.MatrixPublicAdminUserIDs = []string{"alice"}

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid Matrix administrator ID to fail validation")
	}
}

func TestValidateAcceptsFullMatrixAdminIDs(t *testing.T) {
	cfg := Default()
	cfg.MatrixHomeserver = "https://matrix.example.com"
	cfg.MatrixAccessToken = "token"
	cfg.MatrixUserID = "@textaday:example.com"
	cfg.MatrixCryptoPickleKey = "pickle-key"
	cfg.MatrixPublicAdminUserIDs = []string{"@alice:example.com"}
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModel = "test-model"
	cfg.TextADayAIURL = "https://ai.example.com/v1"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate full Matrix administrator ID: %v", err)
	}
}
