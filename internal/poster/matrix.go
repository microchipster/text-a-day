package poster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"textaday/internal/model"
)

type MatrixPoster struct {
	homeserver  string
	accessToken string
	userID      string
	client      *http.Client
	logger      *log.Logger
	mu          sync.Mutex
	spaceIDs    map[string]string
	roomIDs     map[string]string
	transaction atomic.Uint64
}

func NewMatrixPoster(homeserver, accessToken, userID string, logger *log.Logger) *MatrixPoster {
	return &MatrixPoster{
		homeserver:  strings.TrimRight(homeserver, "/"),
		accessToken: accessToken,
		userID:      userID,
		client:      &http.Client{Timeout: 30 * time.Second},
		logger:      logger,
		spaceIDs:    map[string]string{},
		roomIDs:     map[string]string{},
	}
}

func (p *MatrixPoster) EnsureSpace(ctx context.Context, name string) (string, error) {
	p.mu.Lock()
	if id, ok := p.spaceIDs[name]; ok {
		p.mu.Unlock()
		return id, nil
	}
	p.mu.Unlock()
	roomID, err := p.createRoom(ctx, roomCreateRequest{Name: name, Topic: name, Preset: "private_chat", Visibility: "private", CreationContent: map[string]any{"type": "m.space"}})
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.spaceIDs[name] = roomID
	p.mu.Unlock()
	return roomID, nil
}

func (p *MatrixPoster) EnsureRoom(ctx context.Context, spec model.StreamSpec) (string, error) {
	if spec.Room.RoomID != "" {
		return spec.Room.RoomID, nil
	}
	p.mu.Lock()
	if id, ok := p.roomIDs[spec.ID]; ok {
		p.mu.Unlock()
		return id, nil
	}
	p.mu.Unlock()
	preset := "private_chat"
	visibility := "private"
	if spec.Kind == model.StreamKindPublic {
		preset = "public_chat"
		visibility = "public"
	}
	roomID, err := p.createRoom(ctx, roomCreateRequest{Name: spec.Room.Name, Topic: spec.Room.Topic, Preset: preset, Visibility: visibility})
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.roomIDs[spec.ID] = roomID
	p.mu.Unlock()
	return roomID, nil
}

func (p *MatrixPoster) AddRoomToSpace(ctx context.Context, spaceID, roomID string) error {
	if spaceID == "" || roomID == "" {
		return fmt.Errorf("space and room ids are required")
	}
	body := map[string]any{"via": p.viaServers(), "suggested": true}
	_, err := p.doJSON(ctx, http.MethodPut, "/_matrix/client/v3/rooms/"+url.PathEscape(spaceID)+"/state/m.space.child/"+url.PathEscape(roomID), body, nil)
	return err
}

func (p *MatrixPoster) RemoveRoomFromSpace(ctx context.Context, spaceID, roomID string) error {
	if spaceID == "" || roomID == "" {
		return fmt.Errorf("space and room ids are required")
	}
	_, err := p.doJSON(ctx, http.MethodDelete, "/_matrix/client/v3/rooms/"+url.PathEscape(spaceID)+"/state/m.space.child/"+url.PathEscape(roomID), nil, nil)
	return err
}

func (p *MatrixPoster) LeaveRoom(ctx context.Context, roomID string) error {
	if roomID == "" {
		return fmt.Errorf("room id is required")
	}
	_, err := p.doJSON(ctx, http.MethodPost, "/_matrix/client/v3/rooms/"+url.PathEscape(roomID)+"/leave", map[string]string{}, nil)
	return err
}

func (p *MatrixPoster) InviteUser(ctx context.Context, roomID, userID string) error {
	if roomID == "" || userID == "" {
		return fmt.Errorf("room and user ids are required")
	}
	_, err := p.doJSON(ctx, http.MethodPost, "/_matrix/client/v3/rooms/"+url.PathEscape(roomID)+"/invite", map[string]string{"user_id": userID}, nil)
	return err
}

func (p *MatrixPoster) Post(ctx context.Context, post model.Post) error {
	body := strings.TrimSpace(post.Body)
	if body == "" {
		body = strings.TrimSpace(strings.Join(append([]string{post.Title}, post.Messages...), "\n\n"))
	}
	return p.PostMessages(ctx, post.RoomID, []string{body})
}

func (p *MatrixPoster) PostMessages(ctx context.Context, roomID string, messages []string) error {
	for _, message := range messages {
		body := strings.TrimSpace(message)
		if body == "" {
			continue
		}
		req := map[string]string{"msgtype": "m.text", "body": body}
		_, err := p.doJSON(ctx, http.MethodPut, "/_matrix/client/v3/rooms/"+url.PathEscape(roomID)+"/send/m.room.message/"+p.txnID(), req, nil)
		if err != nil {
			return err
		}
	}
	return nil
}

type roomCreateRequest struct {
	Name            string         `json:"name,omitempty"`
	Topic           string         `json:"topic,omitempty"`
	Preset          string         `json:"preset,omitempty"`
	Visibility      string         `json:"visibility,omitempty"`
	CreationContent map[string]any `json:"creation_content,omitempty"`
}

type roomCreateResponse struct {
	RoomID string `json:"room_id"`
}

func (p *MatrixPoster) createRoom(ctx context.Context, req roomCreateRequest) (string, error) {
	var res roomCreateResponse
	if _, err := p.doJSON(ctx, http.MethodPost, "/_matrix/client/v3/createRoom", req, &res); err != nil {
		return "", err
	}
	if res.RoomID == "" {
		return "", fmt.Errorf("matrix createRoom returned no room_id")
	}
	return res.RoomID, nil
}

func (p *MatrixPoster) doJSON(ctx context.Context, method, path string, in any, out any) (*http.Response, error) {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, p.homeserver+path, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, fmt.Errorf("matrix %s %s: %s", method, path, resp.Status)
	}
	if out != nil {
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return nil, err
		}
	} else {
		defer resp.Body.Close()
	}
	return resp, nil
}

func (p *MatrixPoster) viaServers() []string {
	if p.homeserver == "" {
		return nil
	}
	host := strings.TrimPrefix(p.homeserver, "https://")
	host = strings.TrimPrefix(host, "http://")
	if idx := strings.IndexByte(host, '/'); idx >= 0 {
		host = host[:idx]
	}
	if host == "" {
		return nil
	}
	return []string{host}
}

func (p *MatrixPoster) txnID() string {
	return fmt.Sprintf("textaday-%d", p.transaction.Add(1))
}
