// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

type StreamKind string

const (
	StreamKindPublic  StreamKind = "public"
	StreamKindPrivate StreamKind = "private"
)

type RoomSpec struct {
	RoomID      string `json:"room_id"`
	SpaceID     string `json:"space_id"`
	Name        string `json:"name"`
	Topic       string `json:"topic"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
}

type ScheduleSpec struct {
	DailyAt  string `json:"daily_at"`
	Timezone string `json:"timezone"`
}

type SourceSpec struct {
	Kind            string            `json:"kind"`
	Path            string            `json:"path"`
	URL             string            `json:"url"`
	Format          string            `json:"format"`
	KnownWordsPath  string            `json:"known_words_path"`
	ExcludedPath    string            `json:"excluded_path"`
	HistogramPath   string            `json:"histogram_path"`
	DictionaryPath  string            `json:"dictionary_path"`
	RhymePath       string            `json:"rhyme_path"`
	Fields          map[string]string `json:"fields"`
	Metadata        map[string]string `json:"metadata"`
	Limit           int               `json:"limit"`
	RepeatDelayDays int               `json:"repeat_delay_days"`
	FreshFirst      bool              `json:"fresh_first"`
	WeightBias      float64           `json:"weight_bias"`

	// DisableDictionaryFallback keeps a vocab stream to its curated CSV rows.
	DisableDictionaryFallback bool  `json:"disable_dictionary_fallback,omitempty"`
	MinWordFrequency          int64 `json:"min_word_frequency,omitempty"`
	MaxWordFrequency          int64 `json:"max_word_frequency,omitempty"`
}

type SelectionSpec struct {
	FreshFirst      bool `json:"fresh_first"`
	RepeatDelayDays int  `json:"repeat_delay_days"`
	MaxCandidates   int  `json:"max_candidates"`
}

type StreamSpec struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Kind      StreamKind    `json:"kind"`
	Enabled   *bool         `json:"enabled,omitempty"`
	Room      RoomSpec      `json:"room"`
	Schedule  ScheduleSpec  `json:"schedule"`
	Source    SourceSpec    `json:"source"`
	Selection SelectionSpec `json:"selection"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
}

func (s StreamSpec) Deployed() bool {
	return s.Enabled == nil || *s.Enabled
}

type Candidate struct {
	StreamID  string            `json:"stream_id"`
	SourceID  string            `json:"source_id"`
	ItemID    string            `json:"item_id"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Messages  []string          `json:"messages"`
	Tags      []string          `json:"tags"`
	Weight    float64           `json:"weight"`
	Frequency int64             `json:"frequency,omitempty"`
	Metadata  map[string]string `json:"metadata"`
}

func (c Candidate) Fingerprint() string {
	parts := make([]string, 0, 2+len(c.Messages))
	if title := strings.TrimSpace(strings.ToLower(c.Title)); title != "" {
		parts = append(parts, "title:"+title)
	}
	if body := strings.TrimSpace(strings.ToLower(c.Body)); body != "" {
		parts = append(parts, "body:"+body)
	}
	for _, message := range c.Messages {
		if message = strings.TrimSpace(strings.ToLower(message)); message != "" {
			parts = append(parts, "message:"+message)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	joined := strings.Join(parts, "\n")
	sum := sha256.Sum256([]byte(joined))
	return hex.EncodeToString(sum[:])
}

func (c Candidate) AsPost(streamID, roomID string) Post {
	return Post{
		StreamID: streamID,
		RoomID:   roomID,
		ItemID:   c.ItemID,
		Title:    c.Title,
		Body:     c.Body,
		Messages: append([]string(nil), c.Messages...),
		Metadata: cloneMap(c.Metadata),
	}
}

func cloneMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func BoolPtr(v bool) *bool { return &v }

type Post struct {
	StreamID string            `json:"stream_id"`
	RoomID   string            `json:"room_id"`
	ItemID   string            `json:"item_id"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Messages []string          `json:"messages"`
	Metadata map[string]string `json:"metadata"`
}

type SelectionRecord struct {
	StreamID           string            `json:"stream_id"`
	RoomID             string            `json:"room_id"`
	SourceID           string            `json:"source_id"`
	ItemID             string            `json:"item_id"`
	ContentFingerprint string            `json:"content_fingerprint,omitempty"`
	Title              string            `json:"title"`
	Body               string            `json:"body,omitempty"`
	Messages           []string          `json:"messages,omitempty"`
	Status             string            `json:"status"`
	Reason             string            `json:"reason"`
	SelectedAt         time.Time         `json:"selected_at"`
	ShownAt            time.Time         `json:"shown_at"`
	Weight             float64           `json:"weight"`
	Metadata           map[string]string `json:"metadata"`
}

type FeedbackRecord struct {
	StreamID string    `json:"stream_id"`
	RoomID   string    `json:"room_id"`
	ItemID   string    `json:"item_id"`
	Kind     string    `json:"kind"`
	Score    float64   `json:"score"`
	Note     string    `json:"note"`
	At       time.Time `json:"at"`
}

type RoomState struct {
	StreamID  string    `json:"stream_id"`
	RoomID    string    `json:"room_id"`
	SpaceID   string    `json:"space_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type DMRoomState struct {
	UserID    string    `json:"user_id"`
	RoomID    string    `json:"room_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type StreamState struct {
	StreamID     string            `json:"stream_id"`
	RoomID       string            `json:"room_id"`
	SpaceID      string            `json:"space_id"`
	LastRunAt    time.Time         `json:"last_run_at"`
	ScheduledDay string            `json:"scheduled_day"`
	LastItemID   string            `json:"last_item_id"`
	Cursor       string            `json:"cursor"`
	Progress     map[string]string `json:"progress"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type Status struct {
	Streams    []StreamStatus `json:"streams"`
	Rooms      []RoomState    `json:"rooms"`
	Selections int            `json:"selections"`
	Feedback   int            `json:"feedback"`
}

type StreamStatus struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	RoomID    string    `json:"room_id"`
	SpaceID   string    `json:"space_id"`
	LastRunAt time.Time `json:"last_run_at"`
	NextRunAt time.Time `json:"next_run_at"`
	Due       bool      `json:"due"`
}
