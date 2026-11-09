// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package selection

import (
	"testing"
	"time"

	"textaday/internal/model"
)

type fakeHistory struct {
	seenFingerprints  map[string]time.Time
	seen              map[string]time.Time
	neverFingerprints map[string]bool
	never             map[string]bool
	scores            map[string]float64
}

func (f fakeHistory) SeenAt(_, _, itemID string) (time.Time, bool) {
	v, ok := f.seen[itemID]
	return v, ok
}

func (f fakeHistory) SeenFingerprint(_, _, contentFingerprint string) (time.Time, bool) {
	v, ok := f.seenFingerprints[contentFingerprint]
	return v, ok
}

func (f fakeHistory) NeverShow(itemID string) bool { return f.never[itemID] }

func (f fakeHistory) NeverShowFingerprint(_, _, contentFingerprint string) bool {
	return f.neverFingerprints[contentFingerprint]
}

func (f fakeHistory) FeedbackScore(_, _, itemID string) float64 { return f.scores[itemID] }

func TestPickPrefersFreshCandidates(t *testing.T) {
	engine := New(1)
	choice, decision, err := engine.Pick(time.Now(), "stream", "", []model.Candidate{
		{ItemID: "a", Weight: 1},
		{ItemID: "b", Weight: 10},
	}, fakeHistory{seen: map[string]time.Time{"b": time.Now()}}, true, time.Hour)
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if choice.ItemID != "a" {
		t.Fatalf("expected fresh candidate, got %q (%s)", choice.ItemID, decision.Pool)
	}
}

func TestPickSkipsNeverShow(t *testing.T) {
	engine := New(1)
	choice, _, err := engine.Pick(time.Now(), "stream", "", []model.Candidate{
		{ItemID: "a", Weight: 1},
		{ItemID: "b", Weight: 1},
	}, fakeHistory{never: map[string]bool{"a": true}}, false, time.Hour)
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if choice.ItemID != "b" {
		t.Fatalf("expected non-filtered candidate, got %q", choice.ItemID)
	}
}

func TestPickSkipsDuplicateContentAcrossItems(t *testing.T) {
	engine := New(1)
	dup := model.Candidate{ItemID: "a", Title: "Hello", Body: "World"}
	choice, _, err := engine.Pick(time.Now(), "stream", "", []model.Candidate{
		dup,
		{ItemID: "b", Title: "Hello", Body: "World"},
		{ItemID: "c", Title: "Different", Body: "Content"},
	}, fakeHistory{seenFingerprints: map[string]time.Time{dup.Fingerprint(): time.Now()}}, false, time.Hour)
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if choice.ItemID != "c" {
		t.Fatalf("expected duplicate content to be skipped, got %q", choice.ItemID)
	}
}

func TestPickForwardAdvancesInSourceOrder(t *testing.T) {
	now := time.Now()
	engine := New(1)
	candidates := []model.Candidate{{ItemID: "a"}, {ItemID: "b"}, {ItemID: "c"}}
	history := fakeHistory{seen: map[string]time.Time{"a": now}}
	choice, decision, err := engine.PickForward(now, "stream", "", candidates, history, true, time.Hour, "a")
	if err != nil {
		t.Fatalf("pick forward: %v", err)
	}
	if choice.ItemID != "b" || decision.Reason != "selected next from fresh pool" {
		t.Fatalf("expected next fresh candidate, got %q (%s)", choice.ItemID, decision.Reason)
	}
}
