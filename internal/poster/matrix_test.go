//go:build matrix

package poster

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"textaday/internal/model"
)

func TestMatrixPosterPostsMessage(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/rooms/") && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$event"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	poster, err := NewMatrixPoster(context.Background(), server.URL, "token", "@bot:example.com", "pickle-key", "textaday-management", filepath.Join(t.TempDir(), "data"), nil)
	if err != nil {
		t.Fatalf("new poster: %v", err)
	}
	poster.client.Client = server.Client()
	if err := poster.Post(context.Background(), model.Post{RoomID: "!room", Body: "World"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if gotBody["body"] != "World" {
		t.Fatalf("unexpected body: %v", gotBody)
	}
}

func TestMatrixPosterCreatesRoom(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!room"})
			return
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	poster, err := NewMatrixPoster(context.Background(), server.URL, "token", "@bot:example.com", "pickle-key", "textaday-management", filepath.Join(t.TempDir(), "data"), nil)
	if err != nil {
		t.Fatalf("new poster: %v", err)
	}
	poster.client.Client = server.Client()
	roomID, err := poster.EnsureRoom(context.Background(), model.StreamSpec{ID: "stream", Room: model.RoomSpec{Name: "Room", Topic: "Topic"}, Kind: model.StreamKindPublic})
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!room" {
		t.Fatalf("unexpected room id %q", roomID)
	}
	if gotBody["visibility"] != "public" {
		t.Fatalf("unexpected visibility: %v", gotBody["visibility"])
	}
	if gotBody["room_alias_name"] != "stream" {
		t.Fatalf("unexpected alias: %v", gotBody["room_alias_name"])
	}
}

func TestMatrixPosterHandlesManagementCommand(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/rooms/") && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$event"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	poster, err := NewMatrixPoster(context.Background(), server.URL, "token", "@bot:example.com", "pickle-key", "textaday-management", filepath.Join(t.TempDir(), "data"), nil)
	if err != nil {
		t.Fatalf("new poster: %v", err)
	}
	poster.client.Client = server.Client()
	poster.SetCommandHandler(func(context.Context, string) (string, error) {
		return "help output", nil
	})
	poster.handleRoomNameEvent(context.Background(), &event.Event{RoomID: id.RoomID("!mgmt"), Content: event.Content{Parsed: &event.RoomNameEventContent{Name: "textaday-management"}}})
	poster.handleMessageEvent(context.Background(), &event.Event{
		RoomID:  id.RoomID("!mgmt"),
		Sender:  id.UserID("@person:example.com"),
		Type:    event.EventMessage,
		Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
	})
	if gotBody["body"] != "help output" {
		t.Fatalf("unexpected body: %v", gotBody)
	}
}
