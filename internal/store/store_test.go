// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"path/filepath"
	"testing"
	"time"

	"textaday/internal/model"
)

func TestStorePersistsSelectionsAndFeedback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	spec := model.StreamSpec{ID: "stream", Name: "Stream", Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"}}
	if err := st.RegisterSpec(spec); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := st.SetRoom(model.RoomState{StreamID: "stream", RoomID: "!room"}); err != nil {
		t.Fatalf("set room: %v", err)
	}
	selectedAt := time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)
	if err := st.RecordSelection(model.SelectionRecord{StreamID: "stream", RoomID: "!room", ItemID: "item", Status: "shown", SelectedAt: selectedAt, ShownAt: selectedAt}); err != nil {
		t.Fatalf("record selection: %v", err)
	}
	if err := st.RecordFeedback(model.FeedbackRecord{StreamID: "stream", ItemID: "item", Score: 1, Note: "good"}); err != nil {
		t.Fatalf("record feedback: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := len(reopened.RecentSelections("stream", 10)); got != 1 {
		t.Fatalf("expected 1 selection, got %d", got)
	}
	if got := len(reopened.RecentFeedback("stream", 10)); got != 1 {
		t.Fatalf("expected 1 feedback, got %d", got)
	}
}

func TestStoreTracksContentFingerprints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	const fingerprint = "abc123"
	selectedAt := time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)
	if err := st.RecordSelection(model.SelectionRecord{StreamID: "stream", RoomID: "!room", ItemID: "item", ContentFingerprint: fingerprint, Status: "shown", SelectedAt: selectedAt, ShownAt: selectedAt}); err != nil {
		t.Fatalf("record selection: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got, ok := reopened.SeenFingerprint("stream", "!room", fingerprint); !ok || !got.Equal(selectedAt) {
		t.Fatalf("expected seen fingerprint at %v, got %v ok=%v", selectedAt, got, ok)
	}
	if reopened.NeverShowFingerprint("stream", "!room", fingerprint) {
		t.Fatal("fingerprint unexpectedly marked never-show")
	}
}

func TestStorePersistsDMRooms(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetDMRoom(model.DMRoomState{UserID: "@alice:example.com", RoomID: "!dm:example.com"}); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	room, ok := st.DMRoom("@alice:example.com")
	if !ok || room.RoomID != "!dm:example.com" {
		t.Fatalf("dm room = %#v, ok=%v", room, ok)
	}
}

func TestStoreReturnsLastShownItemForFallback(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.RecordSelection(model.SelectionRecord{StreamID: "stream", ItemID: "old", Title: "Old", Body: "Body", Status: "shown"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	record, ok := st.LastShown("stream")
	if !ok || record.ItemID != "old" || record.Body != "Body" {
		t.Fatalf("unexpected fallback record: %+v, ok=%v", record, ok)
	}
}

func TestStoreClaimsScheduledRunOncePerDay(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	claimed, err := st.ClaimScheduledRun("word-of-the-day", "2026-08-11")
	if err != nil || !claimed {
		t.Fatalf("first claim = %v, %v", claimed, err)
	}
	claimed, err = st.ClaimScheduledRun("word-of-the-day", "2026-08-11")
	if err != nil || claimed {
		t.Fatalf("duplicate claim = %v, %v", claimed, err)
	}
	claimed, err = st.ClaimScheduledRun("word-of-the-day", "2026-08-12")
	if err != nil || !claimed {
		t.Fatalf("next-day claim = %v, %v", claimed, err)
	}
}
