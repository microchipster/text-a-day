package app

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"textaday/internal/config"
	"textaday/internal/model"
)

func TestPreviewStream(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><output><id>text-a-day-001</id><title>Why the river matters</title><resume>The river is a recurring image, and the essay uses it to anchor memory.</resume><header>A small essay about attention and place.</header><content>Rivers keep moving even when we do not. The piece argues that attention is a form of stewardship.</content></output></body></html>`))
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:   "text-a-day",
		Name: "Text A Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{Name: "Text A Day"},
		Schedule: model.ScheduleSpec{
			DailyAt:  "09:00",
			Timezone: "UTC",
		},
		Source: model.SourceSpec{Kind: "text_a_day", URL: server.URL},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	result, err := service.PreviewStream(context.Background(), "text-a-day", time.Now().UTC())
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if result.Candidate.ItemID == "" || result.Candidate.Body == "" || len(result.Candidate.Messages) < 2 {
		t.Fatalf("unexpected preview result: %+v", result)
	}
}

func TestPinnedRoomIDIsPersistedAndUsed(t *testing.T) {
	configPath := t.TempDir() + "/textaday.json"
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Streams = []model.StreamSpec{{
		ID:   "text-a-day",
		Name: "Text A Day",
		Kind: model.StreamKindPublic,
		Room: model.RoomSpec{
			RoomID: "!pinned:example.com",
			Name:   "Text A Day",
		},
		Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
		Source:   model.SourceSpec{Kind: "text_a_day", URL: "https://example.com"},
		Selection: model.SelectionSpec{
			FreshFirst:    true,
			MaxCandidates: 128,
		},
	}}
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}
	service, err := New(context.Background(), configPath, log.New(os.Stdout, "", 0))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	roomID, err := service.EnsureRoom(context.Background(), service.ConfiguredStreams()[0])
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!pinned:example.com" {
		t.Fatalf("unexpected room id %q", roomID)
	}
	if stored, ok := service.store.Room("text-a-day"); !ok || stored.RoomID != "!pinned:example.com" {
		t.Fatalf("pinned room not persisted: %+v, ok=%v", stored, ok)
	}
}
