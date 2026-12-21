// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package poster

import (
	"context"
	"fmt"
	"sync"

	"textaday/internal/model"
)

type RoomManager interface {
	EnsureSpace(ctx context.Context, name, displayName string) (string, error)
	EnsureRoom(ctx context.Context, spec model.StreamSpec) (string, error)
	AddRoomToSpace(ctx context.Context, spaceID, roomID string) error
	RemoveRoomFromSpace(ctx context.Context, spaceID, roomID string) error
	LeaveRoom(ctx context.Context, roomID string) error
	InviteUser(ctx context.Context, roomID, userID string) error
	InviteUserToSpace(ctx context.Context, spaceID, userID string) error
	UserInRoom(ctx context.Context, roomID, userID string) (bool, error)
	EnsureDMRoom(ctx context.Context, userID string) (string, error)
}

type DMRoomRegistry interface {
	RegisterDMRoom(roomID, userID string)
}

type Poster interface {
	RoomManager
	Post(ctx context.Context, post model.Post) error
	PostMessages(ctx context.Context, roomID string, messages []string) error
}

type MemoryPoster struct {
	mu    sync.Mutex
	seq   int
	space map[string]string
	room  map[string]string
	Posts []model.Post
}

func NewMemoryPoster() *MemoryPoster {
	return &MemoryPoster{space: map[string]string{}, room: map[string]string{}}
}

func (p *MemoryPoster) EnsureSpace(_ context.Context, name, _ string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id, ok := p.space[name]; ok {
		return id, nil
	}
	p.seq++
	id := fmt.Sprintf("!space-%d", p.seq)
	p.space[name] = id
	return id, nil
}

func (p *MemoryPoster) EnsureRoom(_ context.Context, spec model.StreamSpec) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if spec.ID != "" {
		if id, ok := p.room[spec.ID]; ok {
			return id, nil
		}
	}
	p.seq++
	id := fmt.Sprintf("!room-%d", p.seq)
	if spec.ID != "" {
		p.room[spec.ID] = id
	}
	return id, nil
}

func (p *MemoryPoster) AddRoomToSpace(context.Context, string, string) error      { return nil }
func (p *MemoryPoster) RemoveRoomFromSpace(context.Context, string, string) error { return nil }
func (p *MemoryPoster) LeaveRoom(context.Context, string) error                   { return nil }
func (p *MemoryPoster) InviteUser(context.Context, string, string) error          { return nil }
func (p *MemoryPoster) InviteUserToSpace(context.Context, string, string) error   { return nil }
func (p *MemoryPoster) SetRoomAvatar(context.Context, string, string) error       { return nil }
func (p *MemoryPoster) UserInRoom(context.Context, string, string) (bool, error)  { return false, nil }
func (p *MemoryPoster) EnsureDMRoom(_ context.Context, userID string) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("user id is required")
	}
	return "dm:" + userID, nil
}

func (p *MemoryPoster) Post(_ context.Context, post model.Post) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Posts = append(p.Posts, post)
	return nil
}

func (p *MemoryPoster) PostMessages(_ context.Context, roomID string, messages []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, message := range messages {
		p.Posts = append(p.Posts, model.Post{RoomID: roomID, Body: message})
	}
	return nil
}
