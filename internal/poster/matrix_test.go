// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build matrix

package poster

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"textaday/internal/model"
)

func writeMatrixNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]string{"errcode": "M_NOT_FOUND", "error": "Not found"})
}

func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached before timeout")
}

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
	if err := poster.Post(context.Background(), model.Post{RoomID: "!room", Title: "Heading", Body: "World"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if gotBody["body"] != "Heading\n\nWorld" {
		t.Fatalf("unexpected body: %v", gotBody)
	}
}

func TestMatrixPosterDoesNotDuplicateQuoteAttribution(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/send/m.room.message/") {
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$event"})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami" {
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	poster, err := NewMatrixPoster(context.Background(), server.URL, "token", "@bot:example.com", "pickle-key", "textaday-management", filepath.Join(t.TempDir(), "data"), nil)
	if err != nil {
		t.Fatalf("new poster: %v", err)
	}
	poster.client.Client = server.Client()
	if err := poster.Post(context.Background(), model.Post{
		RoomID:   "!room",
		Title:    "Ada Lovelace",
		Body:     "“A useful quote.”\n\n— Ada Lovelace",
		Metadata: map[string]string{"author": "Ada Lovelace"},
	}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if gotBody["body"] != "“A useful quote.”\n\n— Ada Lovelace" {
		t.Fatalf("unexpected attributed quote body: %v", gotBody["body"])
	}
}

func TestMatrixPosterRequestsRoomKeysFromAllDevicesWhenDeviceIsUnknown(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/sendToDevice/m.room_key_request/"):
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{})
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

	if err := poster.cryptoHelper.requestSession(context.Background(), "!room", "sender-key", "session", "@user:example.com", ""); err != nil {
		t.Fatalf("request session: %v", err)
	}
	messages, ok := gotBody["messages"].(map[string]any)
	if !ok {
		t.Fatalf("missing messages: %v", gotBody)
	}
	userMessages, ok := messages["@user:example.com"].(map[string]any)
	if !ok || userMessages["*"] == nil {
		t.Fatalf("room-key request did not target all user devices: %v", messages)
	}
	botMessages, ok := messages["@bot:example.com"].(map[string]any)
	if !ok || botMessages["*"] == nil {
		t.Fatalf("room-key request did not target all bot devices: %v", messages)
	}
}

func TestMatrixPosterCreatesRoom(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/directory/room/"):
			writeMatrixNotFound(w)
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
	initialState, ok := gotBody["initial_state"].([]any)
	if !ok {
		t.Fatalf("missing initial state: %v", gotBody["initial_state"])
	}
	var historyVisibility string
	for _, rawEvent := range initialState {
		stateEvent, ok := rawEvent.(map[string]any)
		if !ok || stateEvent["type"] != "m.room.history_visibility" {
			continue
		}
		content, ok := stateEvent["content"].(map[string]any)
		if ok {
			historyVisibility, _ = content["history_visibility"].(string)
		}
	}
	if historyVisibility != "shared" {
		t.Fatalf("unexpected history visibility: %q", historyVisibility)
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

func TestMatrixPosterAdoptsExistingPublicRoomAlias(t *testing.T) {
	var created bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/directory/room/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!existing-room"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.power_levels/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"users": map[string]int{}})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.encryption/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"algorithm": "m.megolm.v1.aes-sha2"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.history_visibility/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"history_visibility": "shared"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			created = true
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!unexpected-room"})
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

	roomID, err := poster.EnsureRoom(context.Background(), model.StreamSpec{ID: "stream", Room: model.RoomSpec{Name: "Room"}, Kind: model.StreamKindPublic})
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!existing-room" {
		t.Fatalf("unexpected adopted room ID %q", roomID)
	}
	if created {
		t.Fatal("created duplicate room despite existing public alias")
	}
}

func TestMatrixPosterReplacesStalePublicRoom(t *testing.T) {
	var deletedAlias, createdRoom bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/directory/room/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!stale-room"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.power_levels/"):
			writeMatrixNotFound(w)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/directory/room/"):
			deletedAlias = true
			_ = json.NewEncoder(w).Encode(map[string]string{})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			createdRoom = true
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!new-room"})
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

	roomID, err := poster.EnsureRoom(context.Background(), model.StreamSpec{ID: "stream", Room: model.RoomSpec{Name: "Room"}, Kind: model.StreamKindPublic})
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!new-room" || !deletedAlias || !createdRoom {
		t.Fatalf("stale room was not replaced: id=%q deleted_alias=%v created_room=%v", roomID, deletedAlias, createdRoom)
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
			writeMatrixNotFound(w)
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.name/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$name"})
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
	var historyVisibilityChanged bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case strings.Contains(r.URL.Path, "/directory/room/") && r.Method == http.MethodGet:
			writeMatrixNotFound(w)
		case strings.Contains(r.URL.Path, "/directory/room/") && r.Method == http.MethodPut:
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!room"})
		case strings.Contains(r.URL.Path, "/state/m.room.power_levels/") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"users": map[string]int{}})
		case strings.Contains(r.URL.Path, "/state/m.room.power_levels/") && r.Method == http.MethodPut:
			if err := json.NewDecoder(r.Body).Decode(&powerLevels); err != nil {
				t.Fatalf("decode power levels: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$levels"})
		case strings.Contains(r.URL.Path, "/state/m.room.encryption/") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]string{"algorithm": "m.megolm.v1.aes-sha2"})
		case strings.Contains(r.URL.Path, "/state/m.room.history_visibility/") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]string{"history_visibility": "joined"})
		case strings.Contains(r.URL.Path, "/state/m.room.history_visibility/") && r.Method == http.MethodPut:
			historyVisibilityChanged = true
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$history"})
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
	if historyVisibilityChanged {
		t.Fatal("stricter room history visibility was overwritten")
	}
}

func TestMatrixPosterHandlesManagementCommand(t *testing.T) {
	var gotBody map[string]any
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/rooms/") && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			sent.Add(1)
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
	poster.SetPublicAdminUserIDs([]string{"@admin:example.com"})
	poster.SetCommandHandler(func(context.Context, string) (string, error) {
		return "help output", nil
	})
	poster.handleRoomNameEvent(context.Background(), &event.Event{RoomID: id.RoomID("!mgmt"), Content: event.Content{Parsed: &event.RoomNameEventContent{Name: "textaday-management"}}})
	poster.handleMessageEvent(context.Background(), &event.Event{
		RoomID:  id.RoomID("!mgmt"),
		Sender:  id.UserID("@user:example.com"),
		Type:    event.EventMessage,
		Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
	})
	poster.handleMessageEvent(context.Background(), &event.Event{
		RoomID:  id.RoomID("!mgmt"),
		Sender:  id.UserID("@admin:example.com"),
		Type:    event.EventMessage,
		Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
	})
	waitForCondition(t, 2*time.Second, func() bool { return sent.Load() > 0 })
	if gotBody["body"] != "help output" {
		t.Fatalf("unexpected body: %v", gotBody)
	}
}

func TestMatrixPosterDiscoversAndPersistsPrivateDM(t *testing.T) {
	var gotBody map[string]any
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			sent.Add(1)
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
	var gotUserID string
	poster.SetDMRoomHandler(func(roomID, userID string) {
		if roomID != "!dm" {
			t.Errorf("unexpected persisted room ID %q", roomID)
		}
		gotUserID = userID
	})
	poster.SetDMCommandHandler(func(context.Context, string, string) (string, error) {
		return "help output", nil
	})
	ctx := context.Background()
	for userID := range map[id.UserID]struct{}{"@bot:example.com": {}, "@user:example.com": {}} {
		if err := poster.stateStore.SetMember(ctx, "!dm", userID, &event.MemberEventContent{Membership: event.MembershipJoin}); err != nil {
			t.Fatalf("set member %s: %v", userID, err)
		}
	}

	poster.handleMessageEvent(ctx, &event.Event{
		RoomID:  "!dm",
		Sender:  "@user:example.com",
		Type:    event.EventMessage,
		Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
	})

	if gotUserID != "@user:example.com" {
		t.Fatalf("persisted user ID = %q", gotUserID)
	}
	waitForCondition(t, 2*time.Second, func() bool { return sent.Load() > 0 })
	if gotBody["body"] != "help output" {
		t.Fatalf("unexpected reply: %v", gotBody)
	}
	poster.mu.Lock()
	defer poster.mu.Unlock()
	if got := poster.dmUsers["!dm"]; got != "@user:example.com" {
		t.Fatalf("discovered DM mapping = %q", got)
	}
}

func TestMatrixPosterDetectsMissingMegolmDeviceShare(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami" {
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	poster, err := NewMatrixPoster(context.Background(), server.URL, "token", "@bot:example.com", "pickle-key", "textaday-management", filepath.Join(t.TempDir(), "data"), nil)
	if err != nil {
		t.Fatalf("new poster: %v", err)
	}
	ctx := context.Background()
	roomID := id.RoomID("!room")
	userID := id.UserID("@user:example.com")
	deviceID := id.DeviceID("USERDEVICE")
	session, err := crypto.NewOutboundGroupSession(roomID, &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}, nil)
	if err != nil {
		t.Fatalf("new outbound session: %v", err)
	}
	if err := poster.cryptoStore.AddOutboundGroupSession(ctx, session); err != nil {
		t.Fatalf("store outbound session: %v", err)
	}
	if err := poster.cryptoStore.PutDevices(ctx, userID, map[id.DeviceID]*id.Device{
		deviceID: {UserID: userID, DeviceID: deviceID, IdentityKey: "identity", SigningKey: "signing"},
	}); err != nil {
		t.Fatalf("store device: %v", err)
	}
	if err := poster.cryptoHelper.verifyGroupSessionShared(ctx, roomID, []id.UserID{poster.client.UserID, userID}); err == nil {
		t.Fatal("missing device share was not detected")
	}

	if err := poster.cryptoStore.MarkOutboundGroupSessionShared(ctx, userID, "identity", session.ID()); err != nil {
		t.Fatalf("mark outbound session shared: %v", err)
	}
	if err := poster.cryptoHelper.verifyGroupSessionShared(ctx, roomID, []id.UserID{poster.client.UserID, userID}); err != nil {
		t.Fatalf("valid device share rejected: %v", err)
	}
}

func TestMatrixPosterRepairsPendingRoomKeyAfterEncryptedToDeviceEvent(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/keys/upload":
			_ = json.NewEncoder(w).Encode(map[string]any{"one_time_key_counts": map[string]int{"signed_curve25519": 10}})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/keys/query":
			_ = json.NewEncoder(w).Encode(map[string]any{"device_keys": map[string]any{}})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/sendToDevice/m.room_key_request/"):
			requests.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{})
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
	if err := poster.crypto.Load(context.Background()); err != nil {
		t.Fatalf("load crypto: %v", err)
	}
	request := pendingRoomKeyRequest{
		roomID:    "!dm",
		senderKey: "sender-key",
		sessionID: "session",
		userID:    "@user:example.com",
	}
	poster.mu.Lock()
	poster.roomKeyRequests[roomKeyRequestKey(request.roomID, request.senderKey, request.sessionID)] = request
	poster.mu.Unlock()

	poster.processCryptoSyncResponse(context.Background(), &mautrix.RespSync{
		ToDevice: mautrix.SyncEventsList{Events: []*event.Event{{
			Type:   event.ToDeviceEncrypted,
			Sender: "@user:example.com",
		}}},
	}, "")

	deadline := time.Now().Add(time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if requests.Load() == 0 {
		t.Fatal("encrypted to-device event did not retry pending room-key request")
	}
}

func TestMatrixPosterRepairsOlmKeys(t *testing.T) {
	var uploadedKeys int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/keys/upload":
			var body struct {
				OneTimeKeys map[string]any `json:"one_time_keys"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode key upload: %v", err)
			}
			uploadedKeys = len(body.OneTimeKeys)
			_ = json.NewEncoder(w).Encode(map[string]any{})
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
	if err := poster.crypto.Load(context.Background()); err != nil {
		t.Fatalf("load crypto: %v", err)
	}
	if err := poster.repairOlm(context.Background(), ""); err != nil {
		t.Fatalf("repair Olm: %v", err)
	}
	if uploadedKeys == 0 {
		t.Fatal("Olm repair did not upload a fresh one-time key")
	}
}

func TestMatrixPosterRepairsMismatchedOwnDeviceKeys(t *testing.T) {
	var uploadedDeviceKeys atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/keys/query":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_keys": map[string]any{
					"@bot:example.com": map[string]any{
						"DEVICE": map[string]any{
							"user_id":   "@bot:example.com",
							"device_id": "DEVICE",
							"keys": map[string]string{
								"ed25519:DEVICE":    "stale-signing-key",
								"curve25519:DEVICE": "stale-identity-key",
							},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/keys/upload":
			var body struct {
				DeviceKeys map[string]any `json:"device_keys"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode key upload: %v", err)
			}
			if len(body.DeviceKeys) > 0 {
				uploadedDeviceKeys.Add(1)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"one_time_key_counts": map[string]int{"signed_curve25519": 10}})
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
	if err := poster.crypto.Load(context.Background()); err != nil {
		t.Fatalf("load crypto: %v", err)
	}
	if err := poster.ensureOwnDeviceKeys(context.Background()); err != nil {
		t.Fatalf("repair own device keys: %v", err)
	}
	if uploadedDeviceKeys.Load() != 1 {
		t.Fatalf("device key upload count = %d, want 1", uploadedDeviceKeys.Load())
	}
}

func TestMatrixPosterDiscoversDirectMemberEvent(t *testing.T) {
	persisted := make(chan struct{}, 1)
	var joinCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/join/"):
			joinCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!dm"})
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
	poster.SetDMRoomHandler(func(roomID, userID string) {
		if roomID == "!dm" && userID == "@user:example.com" {
			persisted <- struct{}{}
		}
	})
	ctx := context.Background()
	for userID := range map[id.UserID]struct{}{"@bot:example.com": {}, "@user:example.com": {}} {
		if err := poster.stateStore.SetMember(ctx, "!dm", userID, &event.MemberEventContent{Membership: event.MembershipJoin}); err != nil {
			t.Fatalf("set member %s: %v", userID, err)
		}
	}
	stateKey := "@bot:example.com"
	poster.handleRoomMemberEvent(ctx, &event.Event{
		RoomID:   "!dm",
		Sender:   "@user:example.com",
		StateKey: &stateKey,
		Type:     event.StateMember,
		Content:  event.Content{Parsed: &event.MemberEventContent{Membership: event.MembershipInvite, IsDirect: true}},
	})

	select {
	case <-persisted:
	case <-time.After(time.Second):
		t.Fatal("direct member event did not persist DM")
	}
	if joinCount.Load() == 0 {
		t.Fatal("direct member event did not join DM")
	}
	poster.mu.Lock()
	defer poster.mu.Unlock()
	if got := poster.dmUsers["!dm"]; got != "@user:example.com" {
		t.Fatalf("direct member mapping = %q", got)
	}
}

func TestMatrixPosterRejectsPublicAndGroupRoomsAsDMs(t *testing.T) {
	var replies atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/send/m.room.message/"):
			replies.Add(1)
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
	poster.SetDMCommandHandler(func(context.Context, string, string) (string, error) { return "unexpected", nil })
	ctx := context.Background()
	for roomID, users := range map[id.RoomID][]id.UserID{
		"!public": {"@bot:example.com", "@user:example.com"},
		"!group":  {"@bot:example.com", "@user:example.com", "@other:example.com"},
	} {
		for _, userID := range users {
			if err := poster.stateStore.SetMember(ctx, roomID, userID, &event.MemberEventContent{Membership: event.MembershipJoin}); err != nil {
				t.Fatalf("set member %s in %s: %v", userID, roomID, err)
			}
		}
	}
	if err := poster.stateStore.SetJoinRules(ctx, "!public", &event.JoinRulesEventContent{JoinRule: event.JoinRulePublic}); err != nil {
		t.Fatalf("set public join rules: %v", err)
	}
	for _, roomID := range []id.RoomID{"!public", "!group"} {
		poster.handleMessageEvent(ctx, &event.Event{
			RoomID:  roomID,
			Sender:  "@user:example.com",
			Type:    event.EventMessage,
			Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "help"}},
		})
	}
	if replies.Load() != 0 {
		t.Fatalf("replied to non-DM rooms: %d", replies.Load())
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
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (managementCalls != 0 || privateCalls != 2 || len(bodies) != 2) {
		time.Sleep(10 * time.Millisecond)
	}
	if managementCalls != 0 || privateCalls != 2 {
		t.Fatalf("unexpected handler calls: management=%d private=%d", managementCalls, privateCalls)
	}
	if len(bodies) != 2 || bodies[0] != "private" || bodies[1] != "private" {
		t.Fatalf("unexpected replies: %v", bodies)
	}
}

func TestMatrixPosterEnsuresShortDMName(t *testing.T) {
	var names []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/profile/") && strings.HasSuffix(r.URL.Path, "/displayname"):
			_ = json.NewEncoder(w).Encode(map[string]string{"displayname": "textaday"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create room body: %v", err)
			}
			names = append(names, body["name"].(string))
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!dm"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.name/"):
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode room name body: %v", err)
			}
			names = append(names, body["name"].(string))
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$name"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.encryption/"):
			_ = json.NewEncoder(w).Encode(map[string]string{"algorithm": "m.megolm.v1.aes-sha2"})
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
	roomID, err := poster.EnsureDMRoom(context.Background(), "@admin:example.com")
	if err != nil {
		t.Fatalf("create DM: %v", err)
	}
	if roomID != "!dm" {
		t.Fatalf("unexpected room ID %q", roomID)
	}
	for _, userID := range []id.UserID{"@bot:example.com", "@admin:example.com"} {
		if err := poster.stateStore.SetMember(context.Background(), id.RoomID(roomID), userID, &event.MemberEventContent{Membership: event.MembershipJoin}); err != nil {
			t.Fatalf("set DM member %s: %v", userID, err)
		}
	}
	poster.RegisterDMRoom(roomID, "@admin:example.com")
	if _, err := poster.EnsureDMRoom(context.Background(), "@admin:example.com"); err != nil {
		t.Fatalf("reconcile DM: %v", err)
	}
	if len(names) != 2 || names[0] != "textaday" || names[1] != "textaday" {
		t.Fatalf("unexpected room names: %v", names)
	}
}

func TestMatrixPosterReplacesEmptyDMRoom(t *testing.T) {
	var leftRoom, createdRoom atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/leave"):
			leftRoom.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!stale"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			createdRoom.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!fresh"})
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
	poster.RegisterDMRoom("!stale", "@admin:example.com")
	if err := poster.stateStore.SetMember(context.Background(), "!stale", "@bot:example.com", &event.MemberEventContent{Membership: event.MembershipJoin}); err != nil {
		t.Fatalf("set bot membership: %v", err)
	}

	roomID, err := poster.EnsureDMRoom(context.Background(), "@admin:example.com")
	if err != nil {
		t.Fatalf("ensure replacement DM: %v", err)
	}
	if roomID != "!fresh" {
		t.Fatalf("room ID = %q, want fresh room", roomID)
	}
	if leftRoom.Load() != 1 || createdRoom.Load() != 1 {
		t.Fatalf("stale DM cleanup/create counts = %d/%d, want 1/1", leftRoom.Load(), createdRoom.Load())
	}
	poster.mu.Lock()
	defer poster.mu.Unlock()
	if _, ok := poster.dmUsers["!stale"]; ok {
		t.Fatal("stale DM remained registered")
	}
	if poster.dmUsers["!fresh"] != "@admin:example.com" {
		t.Fatalf("fresh DM mapping = %q", poster.dmUsers["!fresh"])
	}
}

func TestMatrixPosterRecoversUnrecoverableAdminDM(t *testing.T) {
	var createRoomCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			createRoomCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!replacement"})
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
	poster.SetDMAdminUserIDs([]string{"@admin:example.com"})
	poster.RegisterDMRoom("!broken", "@admin:example.com")

	callback := make(chan string, 1)
	poster.SetDMRoomHandler(func(roomID, userID string) {
		if userID != "@admin:example.com" {
			t.Errorf("unexpected callback user ID %q", userID)
		}
		callback <- roomID
	})

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			poster.recoverDM(context.Background(), "!broken")
		}()
	}
	wg.Wait()

	select {
	case roomID := <-callback:
		if roomID != "!replacement" {
			t.Fatalf("unexpected replacement room ID %q", roomID)
		}
	default:
		t.Fatal("replacement room callback was not invoked")
	}
	if calls := createRoomCalls.Load(); calls != 1 {
		t.Fatalf("expected one replacement room, got %d", calls)
	}

	poster.mu.Lock()
	defer poster.mu.Unlock()
	if _, ok := poster.dmUsers["!broken"]; ok {
		t.Fatal("broken room remained mapped")
	}
	if got := poster.dmUsers["!replacement"]; got != "@admin:example.com" {
		t.Fatalf("replacement room mapping = %q", got)
	}
	if got := poster.dmRecovery["!broken"]; got != "!replacement" {
		t.Fatalf("recovery mapping = %q", got)
	}
}

func TestMatrixPosterRecoversNonAdminDM(t *testing.T) {
	var createRoomCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			createRoomCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!unexpected"})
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
	poster.RegisterDMRoom("!user", "@user:example.com")

	poster.recoverDM(context.Background(), "!user")

	if calls := createRoomCalls.Load(); calls != 1 {
		t.Fatalf("expected replacement for non-admin DM: %d", calls)
	}
	poster.mu.Lock()
	defer poster.mu.Unlock()
	if got := poster.dmUsers["!unexpected"]; got != "@user:example.com" {
		t.Fatalf("replacement room mapping = %q", got)
	}
}

func TestMatrixPosterRestoresAdminDMWhenRecoveryFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"errcode": "M_UNKNOWN", "error": "create failed"})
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
	poster.SetDMAdminUserIDs([]string{"@admin:example.com"})
	poster.RegisterDMRoom("!broken", "@admin:example.com")

	poster.recoverDM(context.Background(), "!broken")

	poster.mu.Lock()
	defer poster.mu.Unlock()
	if got := poster.dmUsers["!broken"]; got != "@admin:example.com" {
		t.Fatalf("admin room mapping after failed recovery = %q", got)
	}
	if _, ok := poster.dmRecovery["!broken"]; ok {
		t.Fatal("failed recovery remained marked")
	}
}

func TestMatrixPosterRetriesOnTransientHTTP502(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_matrix/client/v3/account/whoami":
			_ = json.NewEncoder(w).Encode(map[string]string{"user_id": "@bot:example.com", "device_id": "DEVICE"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/_matrix/client/v3/directory/room/"):
			attempts++
			if attempts < 3 {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]string{"errcode": "M_BAD_GATEWAY", "error": "gateway timeout/bad gateway"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!room:example.com"})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.canonical_alias"):
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$alias_event"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/m.room.power_levels"):
			_ = json.NewEncoder(w).Encode(map[string]any{"users": map[string]int{"@bot:example.com": 100}})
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
	poster.client.DefaultHTTPBackoff = 10 * time.Millisecond

	if poster.client.DefaultHTTPRetries != 4 {
		t.Fatalf("expected DefaultHTTPRetries 4, got %d", poster.client.DefaultHTTPRetries)
	}

	alias := id.RoomAlias("#text-a-day:example.com")
	if err := poster.reconcilePublicRoom(context.Background(), "!room:example.com", alias); err != nil {
		t.Fatalf("expected reconcilePublicRoom to succeed after retry, got: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts (2 transient 502s + 1 success), got %d", attempts)
	}
}

func TestPermanentKeyUploadError(t *testing.T) {
	overLimit := errors.New(`matrix key upload retry: M_TOO_LARGE (HTTP 400): Uploading 100 more signed_curve25519 one-time keys would leave the device holding 53500, over the limit of 500`)
	if !permanentKeyUploadError(overLimit) {
		t.Fatal("M_TOO_LARGE must be treated as permanent")
	}
	if permanentKeyUploadError(errors.New("connection reset")) {
		t.Fatal("transient errors must stay retryable")
	}
	if permanentKeyUploadError(nil) {
		t.Fatal("nil must not be permanent")
	}
}
