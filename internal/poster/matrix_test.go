package poster

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"textaday/internal/model"
)

func TestMatrixPosterPostsMessage(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/_matrix/client/v3/rooms/!room/send/m.room.message/textaday-1":
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"event_id": "$event"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	poster := NewMatrixPoster(server.URL, "token", "@bot:example.com", nil)
	poster.client = server.Client()
	if err := poster.Post(context.Background(), model.Post{RoomID: "!room", Body: "World"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if gotBody["body"] != "World" {
		t.Fatalf("unexpected body: %v", gotBody)
	}
}

func TestMatrixPosterCreatesRoom(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom" {
			_ = json.NewEncoder(w).Encode(map[string]string{"room_id": "!room"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	poster := NewMatrixPoster(server.URL, "token", "@bot:example.com", nil)
	poster.client = server.Client()
	roomID, err := poster.EnsureRoom(context.Background(), model.StreamSpec{ID: "stream", Room: model.RoomSpec{Name: "Room", Topic: "Topic"}, Kind: model.StreamKindPublic})
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	if roomID != "!room" {
		t.Fatalf("unexpected room id %q", roomID)
	}
}
