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
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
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
	poster.SetPublicAdminUserIDs([]string{"@bot:example.com", "@admin:example.com"})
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
	if gotBody["preset"] != "public_chat" {
		t.Fatalf("unexpected preset: %v", gotBody["preset"])
	}
	creation, ok := gotBody["creation_content"].(map[string]any)
	if !ok || creation["type"] != "m.room" {
		t.Fatalf("unexpected creation content: %v", gotBody["creation_content"])
	}
	levels, ok := gotBody["power_level_content_override"].(map[string]any)
	if !ok {
		t.Fatalf("missing power-level override: %v", gotBody)
	}
	users, ok := levels["users"].(map[string]any)
	if !ok || users["@admin:example.com"] != float64(100) {
		t.Fatalf("unexpected public admins: %v", levels["users"])
	}
}

func TestMatrixPosterCreatesPublicSpace(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!space"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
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
	poster.SetPublicAdminUserIDs([]string{"@bot:example.com", "@admin:example.com"})
	spaceID, err := poster.EnsureSpace(context.Background(), "textaday-daily-streams", "Text a day")
	if err != nil {
		t.Fatalf("ensure space: %v", err)
	}
	if spaceID != "!space" {
		t.Fatalf("unexpected space id %q", spaceID)
	}
	if gotBody["visibility"] != "public" || gotBody["preset"] != "public_chat" {
		t.Fatalf("unexpected public space settings: %v", gotBody)
	}
	creation, ok := gotBody["creation_content"].(map[string]any)
	if !ok || creation["type"] != "m.space" {
		t.Fatalf("unexpected space creation content: %v", gotBody["creation_content"])
	}
	if gotBody["name"] != "Text a day" {
		t.Fatalf("unexpected space display name: %v", gotBody["name"])
	}
	if gotBody["room_alias_name"] != "space-textaday-daily-streams" {
		t.Fatalf("unexpected space alias: %v", gotBody["room_alias_name"])
	}
	powerLevels, ok := gotBody["power_level_content_override"].(map[string]any)
	if !ok {
		t.Fatalf("missing power level override: %v", gotBody["power_level_content_override"])
	}
	users, ok := powerLevels["users"].(map[string]any)
	if !ok || users["@admin:example.com"] != float64(100) {
		t.Fatalf("human admin missing from power levels: %v", powerLevels["users"])
	}
	if _, ok := users["@bot:example.com"]; ok {
		t.Fatalf("creator must not be included in power levels: %v", users)
	}
}

func TestMatrixPosterReplacesStalePublicSpace(t *testing.T) {
	var deletedAlias, createdSpace bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/directory/room/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!stale-space"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.power_levels/"):
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"errcode": "M_NOT_FOUND", "error": "Event not found"})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/directory/room/"):
			deletedAlias = true
			_ = json.NewEncoder(w).Encode(map[string]string{})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			createdSpace = true
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!new-space"})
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

	spaceID, err := poster.EnsureSpace(context.Background(), "textaday-daily-streams", "Text a day")
	if err != nil {
		t.Fatalf("ensure space: %v", err)
	}
	if spaceID != "!new-space" || !deletedAlias || !createdSpace {
		t.Fatalf("stale space was not replaced: id=%q deleted_alias=%v created_space=%v", spaceID, deletedAlias, createdSpace)
	}
}

func TestMatrixPosterRepairsPinnedPublicRoom(t *testing.T) {
	var powerLevels map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case strings.Contains(r.URL.Path, "/directory/room/") && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.URL.Path, "/directory/room/") && r.Method == http.MethodPut:
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!room"})
		case strings.Contains(r.URL.Path, "/state/m.room.power_levels/") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"users": map[string]int{}})
		case strings.Contains(r.URL.Path, "/state/m.room.power_levels/") && r.Method == http.MethodPut:
			if err := json.NewDecoder(r.Body).Decode(&powerLevels); err != nil {
				t.Fatalf("decode power levels: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$levels"})
		case strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/") && r.Method == http.MethodPut:
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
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
	poster.SetPublicAdminUserIDs([]string{"@bot:example.com", "@admin:example.com"})
	roomID, err := poster.EnsureRoom(context.Background(), model.StreamSpec{ID: "Pinned Room", Room: model.RoomSpec{RoomID: "!room", Name: "Room"}, Kind: model.StreamKindPublic})
	if err != nil {
		t.Fatalf("repair pinned room: %v", err)
	}
	if roomID != "!room" {
		t.Fatalf("unexpected room id %q", roomID)
	}
	users, ok := powerLevels["users"].(map[string]any)
	if !ok || users["@admin:example.com"] != float64(100) {
		t.Fatalf("public admin was not restored: %v", powerLevels)
	}
	if _, ok := users["@bot:example.com"]; ok {
		t.Fatalf("room creator must not be included in public admins: %v", powerLevels)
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

func TestMatrixPosterRoutesAdminDMToManagementHandler(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/rooms/") && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			bodies = append(bodies, body["body"].(string))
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
	var managementCalls, privateCalls int
	poster.SetCommandHandler(func(context.Context, string) (string, error) {
		managementCalls++
		return "management", nil
	})
	poster.SetDMCommandHandler(func(context.Context, string, string) (string, error) {
		privateCalls++
		return "private", nil
	})
	poster.SetDMAdminUserIDs([]string{" @admin:example.com "})
	poster.RegisterDMRoom("!admin", "@admin:example.com")
	poster.RegisterDMRoom("!user", "@user:example.com")

	for roomID, userID := range map[id.RoomID]id.UserID{
		"!admin": "@admin:example.com",
		"!user":  "@user:example.com",
	} {
		poster.handleMessageEvent(context.Background(), &event.Event{
			RoomID:  roomID,
			Sender:  userID,
			Type:    event.EventMessage,
			Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
		})
	}
	if managementCalls != 1 || privateCalls != 1 {
		t.Fatalf("unexpected handler calls: management=%d private=%d", managementCalls, privateCalls)
	}
	if len(bodies) != 2 || bodies[0] == bodies[1] {
		t.Fatalf("unexpected replies: %v", bodies)
	}
}
