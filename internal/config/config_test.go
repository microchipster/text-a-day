// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestSaveLoadPreservesPinnedRoomID(t *testing.T) {
	cfg := Default()
	cfg.TextADayAIAPIKey = "test-key"
	cfg.TextADayAIModels = []string{"test-model"}
	cfg.TextADayAIURLs = []string{"https://ai.example.com/v1"}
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

func TestLoadUsesProviderNeutralAIEnvironmentWhenConfigIsEmpty(t *testing.T) {
	t.Setenv("TEXTADAY_AI_API_KEY", "environment-key")
	t.Setenv("TEXTADAY_AI_MODELS", "environment-model-1, environment-model-2")
	t.Setenv("TEXTADAY_AI_URLS", "https://ai.example.com/v1")
	path := filepath.Join(t.TempDir(), "textaday.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TextADayAIAPIKey != "environment-key" || len(cfg.TextADayModels()) != 2 || cfg.TextADayModels()[0] != "environment-model-1" || cfg.TextADayURLs()[0] != "https://ai.example.com/v1" {
		t.Fatalf("AI environment was not applied: key=%q models=%v urls=%v", cfg.TextADayAIAPIKey, cfg.TextADayModels(), cfg.TextADayURLs())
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
			if stream.Source.Path != filepath.Join(configDir, "vocab_pool.csv") || stream.Source.KnownWordsPath != filepath.Join(configDir, "known_words.txt") || stream.Source.ExcludedPath != filepath.Join(configDir, "word_exclusions.txt") || stream.Source.DictionaryPath != filepath.Join(configDir, "dictionary.db") {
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
	cfg.TextADayAIModels = []string{"test-model"}
	cfg.TextADayAIURLs = []string{"https://ai.example.com/v1"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate full Matrix administrator ID: %v", err)
	}
}

func TestValidateRequiresTrendsURLAndTokenTogether(t *testing.T) {
	cfg := Default()
	cfg.TrendsURL = "https://trends.example.com"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected trends URL without token to fail validation")
	}
	cfg.TrendsToken = "token"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate trends pair: %v", err)
	}
}
