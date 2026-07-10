package config

import (
	"path/filepath"
	"testing"

	"textaday/internal/model"
)

func TestSaveLoadPreservesPinnedRoomID(t *testing.T) {
	cfg := Default()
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
