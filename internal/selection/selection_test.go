package selection

import (
	"testing"
	"time"

	"textaday/internal/model"
)

type fakeHistory struct {
	seen   map[string]time.Time
	never  map[string]bool
	scores map[string]float64
}

func (f fakeHistory) SeenAt(_, itemID string) (time.Time, bool) {
	v, ok := f.seen[itemID]
	return v, ok
}

func (f fakeHistory) NeverShow(itemID string) bool { return f.never[itemID] }

func (f fakeHistory) FeedbackScore(_, itemID string) float64 { return f.scores[itemID] }

func TestPickPrefersFreshCandidates(t *testing.T) {
	engine := New(1)
	choice, decision, err := engine.Pick(time.Now(), "stream", []model.Candidate{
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
	choice, _, err := engine.Pick(time.Now(), "stream", []model.Candidate{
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
