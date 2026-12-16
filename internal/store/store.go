// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"textaday/internal/model"
)

type State struct {
	Rooms        map[string]model.RoomState   `json:"rooms"`
	DMRooms      map[string]model.DMRoomState `json:"dm_rooms"`
	Streams      map[string]model.StreamState `json:"streams"`
	Specs        map[string]model.StreamSpec  `json:"specs"`
	Selections   []model.SelectionRecord      `json:"selections"`
	Feedback     []model.FeedbackRecord       `json:"feedback"`
	RequestCache map[string]RequestCacheEntry `json:"request_cache"`
}

type RequestCacheEntry struct {
	Value    string    `json:"value,omitempty"`
	RetryAt  time.Time `json:"retry_at,omitempty"`
	Failures int       `json:"failures,omitempty"`
}

type Store struct {
	mu    sync.Mutex
	path  string
	state State
}

func Open(path string) (*Store, error) {
	store := &Store{path: path, state: emptyState()}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func emptyState() State {
	return State{
		Rooms:        map[string]model.RoomState{},
		DMRooms:      map[string]model.DMRoomState{},
		Streams:      map[string]model.StreamState{},
		Specs:        map[string]model.StreamSpec{},
		RequestCache: map[string]RequestCacheEntry{},
	}
}

func (s *Store) load() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil && filepath.Dir(s.path) != "." {
		return err
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s.persist()
		}
		return err
	}
	if len(data) == 0 {
		return s.persist()
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return fmt.Errorf("parse state: %w", err)
	}
	if s.state.Rooms == nil {
		s.state.Rooms = map[string]model.RoomState{}
	}
	if s.state.DMRooms == nil {
		s.state.DMRooms = map[string]model.DMRoomState{}
	}
	if s.state.Streams == nil {
		s.state.Streams = map[string]model.StreamState{}
	}
	if s.state.Specs == nil {
		s.state.Specs = map[string]model.StreamSpec{}
	}
	if s.state.Selections == nil {
		s.state.Selections = []model.SelectionRecord{}
	}
	if s.state.Feedback == nil {
		s.state.Feedback = []model.FeedbackRecord{}
	}
	if s.state.RequestCache == nil {
		s.state.RequestCache = map[string]RequestCacheEntry{}
	}
	return nil
}

func (s *Store) CachedRequest(key string, now time.Time) (string, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.state.RequestCache[key]
	if !ok {
		return "", false, false
	}
	if entry.Value != "" {
		return entry.Value, true, false
	}
	return "", false, !entry.RetryAt.IsZero() && now.Before(entry.RetryAt)
}

func (s *Store) CacheRequestSuccess(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.RequestCache[key] = RequestCacheEntry{Value: value}
	return s.persist()
}

func (s *Store) CacheRequestFailure(key string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.state.RequestCache[key]
	entry.Failures++
	delay := time.Minute * time.Duration(1<<min(entry.Failures, 5))
	entry.RetryAt = now.Add(delay)
	entry.Value = ""
	s.state.RequestCache[key] = entry
	return s.persist()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Store) SetDMRoom(room model.DMRoomState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if room.UserID == "" || room.RoomID == "" {
		return fmt.Errorf("user id and room id are required")
	}
	if room.UpdatedAt.IsZero() {
		room.UpdatedAt = time.Now().UTC()
	}
	s.state.DMRooms[room.UserID] = room
	return s.persist()
}

func (s *Store) DMRoom(userID string) (model.DMRoomState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room, ok := s.state.DMRooms[userID]
	return room, ok
}

func (s *Store) DMRooms() map[string]model.DMRoomState {
	s.mu.Lock()
	defer s.mu.Unlock()
	rooms := make(map[string]model.DMRoomState, len(s.state.DMRooms))
	for userID, room := range s.state.DMRooms {
		rooms[userID] = room
	}
	return rooms
}

func (s *Store) persist() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persist()
}

func (s *Store) RegisterSpec(spec model.StreamSpec) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Specs[spec.ID] = spec
	if _, ok := s.state.Streams[spec.ID]; !ok {
		s.state.Streams[spec.ID] = model.StreamState{StreamID: spec.ID, Progress: map[string]string{}}
	}
	return s.persist()
}

func (s *Store) RemoveStream(streamID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.Specs, streamID)
	delete(s.state.Rooms, streamID)
	delete(s.state.Streams, streamID)
	filteredSelections := s.state.Selections[:0]
	for _, rec := range s.state.Selections {
		if rec.StreamID != streamID {
			filteredSelections = append(filteredSelections, rec)
		}
	}
	s.state.Selections = filteredSelections
	filteredFeedback := s.state.Feedback[:0]
	for _, rec := range s.state.Feedback {
		if rec.StreamID != streamID {
			filteredFeedback = append(filteredFeedback, rec)
		}
	}
	s.state.Feedback = filteredFeedback
	return s.persist()
}

func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = emptyState()
	return s.persist()
}

func (s *Store) SetRoom(room model.RoomState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	room.UpdatedAt = time.Now().UTC()
	if room.CreatedAt.IsZero() {
		room.CreatedAt = room.UpdatedAt
	}
	s.state.Rooms[room.StreamID] = room
	return s.persist()
}

func (s *Store) Room(streamID string) (model.RoomState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room, ok := s.state.Rooms[streamID]
	return room, ok
}

func (s *Store) StreamState(streamID string) model.StreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.state.Streams[streamID]
	if !ok {
		state = model.StreamState{StreamID: streamID, Progress: map[string]string{}}
	}
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	return state
}

func (s *Store) UpdateStreamState(state model.StreamState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state.UpdatedAt = time.Now().UTC()
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	s.state.Streams[state.StreamID] = state
	return s.persist()
}

// ClaimScheduledRun reserves one scheduled send for stream and local calendar day.
func (s *Store) ClaimScheduledRun(streamID, day string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state.Streams[streamID]
	if state.StreamID == "" {
		state.StreamID = streamID
	}
	if state.ScheduledDay == day {
		return false, nil
	}
	state.ScheduledDay = day
	state.UpdatedAt = time.Now().UTC()
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	s.state.Streams[streamID] = state
	return true, s.persist()
}

func (s *Store) RecordSelection(rec model.SelectionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.SelectedAt.IsZero() {
		rec.SelectedAt = time.Now().UTC()
	}
	if rec.ShownAt.IsZero() {
		rec.ShownAt = rec.SelectedAt
	}
	s.state.Selections = append(s.state.Selections, rec)
	return s.persist()
}

func historyScope(streamID, roomID string) string {
	if roomID == "" {
		return streamID
	}
	return streamID + "|" + roomID
}

func (s *Store) SeenFingerprint(streamID, roomID, contentFingerprint string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.state.Selections) - 1; i >= 0; i-- {
		rec := s.state.Selections[i]
		if rec.ContentFingerprint == contentFingerprint && rec.Status == "shown" && historyScope(rec.StreamID, rec.RoomID) == historyScope(streamID, roomID) {
			seen := rec.ShownAt
			if seen.IsZero() {
				seen = rec.SelectedAt
			}
			return seen, true
		}
	}
	return time.Time{}, false
}

func (s *Store) NeverShowFingerprint(streamID, roomID, contentFingerprint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.state.Selections) - 1; i >= 0; i-- {
		rec := s.state.Selections[i]
		if rec.ContentFingerprint == contentFingerprint && rec.Status == "never-show" && historyScope(rec.StreamID, rec.RoomID) == historyScope(streamID, roomID) {
			return true
		}
	}
	return false
}

func (s *Store) SeenAt(streamID, roomID, itemID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.state.Selections) - 1; i >= 0; i-- {
		rec := s.state.Selections[i]
		if rec.ItemID == itemID && rec.Status == "shown" && historyScope(rec.StreamID, rec.RoomID) == historyScope(streamID, roomID) {
			seen := rec.ShownAt
			if seen.IsZero() {
				seen = rec.SelectedAt
			}
			return seen, true
		}
	}
	return time.Time{}, false
}

func (s *Store) FeedbackScore(streamID, roomID, itemID string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var score float64
	for _, rec := range s.state.Feedback {
		if rec.ItemID == itemID && historyScope(rec.StreamID, rec.RoomID) == historyScope(streamID, roomID) {
			score += rec.Score
		}
	}
	return score
}

func (s *Store) RecordFeedback(rec model.FeedbackRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.At.IsZero() {
		rec.At = time.Now().UTC()
	}
	s.state.Feedback = append(s.state.Feedback, rec)
	return s.persist()
}

func (s *Store) RecentFeedback(streamID string, limit int) []model.FeedbackRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > len(s.state.Feedback) {
		limit = len(s.state.Feedback)
	}
	result := make([]model.FeedbackRecord, 0, limit)
	for i := len(s.state.Feedback) - 1; i >= 0 && len(result) < limit; i-- {
		rec := s.state.Feedback[i]
		if streamID == "" || rec.StreamID == streamID {
			result = append(result, rec)
		}
	}
	return result
}

func (s *Store) MarkNeverShow(itemID, reason string) error {
	return s.RecordSelection(model.SelectionRecord{ItemID: itemID, Status: "never-show", Reason: reason, SelectedAt: time.Now().UTC(), ShownAt: time.Now().UTC()})
}

func (s *Store) NeverShow(itemID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.state.Selections) - 1; i >= 0; i-- {
		rec := s.state.Selections[i]
		if rec.ItemID == itemID && rec.Status == "never-show" {
			return true
		}
	}
	return false
}

// SelectionsFor returns every selection record for a stream and room.
func (s *Store) SelectionsFor(streamID, roomID string) []model.SelectionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]model.SelectionRecord, 0, len(s.state.Selections))
	for _, rec := range s.state.Selections {
		if rec.StreamID == streamID && (roomID == "" || rec.RoomID == roomID) {
			result = append(result, rec)
		}
	}
	return result
}

func (s *Store) RecentSelections(streamID string, limit int) []model.SelectionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > len(s.state.Selections) {
		limit = len(s.state.Selections)
	}
	result := make([]model.SelectionRecord, 0, limit)
	for i := len(s.state.Selections) - 1; i >= 0 && len(result) < limit; i-- {
		rec := s.state.Selections[i]
		if streamID == "" || rec.StreamID == streamID {
			result = append(result, rec)
		}
	}
	return result
}

func (s *Store) LastShown(streamID string) (model.SelectionRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.state.Selections) - 1; i >= 0; i-- {
		rec := s.state.Selections[i]
		if rec.StreamID == streamID && rec.Status == "shown" {
			return rec, true
		}
	}
	return model.SelectionRecord{}, false
}

func (s *Store) Status() model.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	streams := make([]model.StreamStatus, 0, len(s.state.Specs))
	for id, spec := range s.state.Specs {
		state := s.state.Streams[id]
		streams = append(streams, model.StreamStatus{ID: id, Name: spec.Name, RoomID: state.RoomID, SpaceID: state.SpaceID, LastRunAt: state.LastRunAt, NextRunAt: state.LastRunAt, Due: false})
	}
	sort.Slice(streams, func(i, j int) bool { return streams[i].ID < streams[j].ID })
	rooms := make([]model.RoomState, 0, len(s.state.Rooms))
	for _, room := range s.state.Rooms {
		rooms = append(rooms, room)
	}
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].StreamID < rooms[j].StreamID })
	return model.Status{Streams: streams, Rooms: rooms, Selections: len(s.state.Selections), Feedback: len(s.state.Feedback)}
}

func (s *Store) Specs() map[string]model.StreamSpec {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make(map[string]model.StreamSpec, len(s.state.Specs))
	for k, v := range s.state.Specs {
		result[k] = v
	}
	return result
}
