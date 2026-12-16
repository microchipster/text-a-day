package app

import (
	"math/rand"
	"testing"
	"time"

	"textaday/internal/model"
)

func quoteCandidate(id, author, score string) model.Candidate {
	return model.Candidate{
		ItemID:   id,
		Title:    author,
		Metadata: map[string]string{"quote": "quote " + id, "author": author, "score": score},
	}
}

func TestQuoteDBEligibleHonorsSeenNeverShowCapAndCooldown(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	pool := []model.Candidate{
		quoteCandidate("q1", "Alice", "5"),
		quoteCandidate("q2", "Alice", "4"),
		quoteCandidate("q3", "Bob", "4"),
		quoteCandidate("q4", "Carol", "3"),
	}
	seen := map[string]bool{"q1": true}
	never := map[string]bool{"q4": true}
	counts := map[string]int{"bob": 20}
	last := map[string]time.Time{"alice": now.AddDate(0, 0, -10)}

	got := quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorPolicy{cooldownDays: 90, cap: 20}, never)
	// q1 seen, q3 cap reached, q4 never-show; only q2 remains (Alice was shown 10 days ago, inside cooldown too)
	if len(got) != 0 {
		t.Fatalf("got %d eligible, want 0 (q2 blocked by cooldown): %+v", len(got), got)
	}
	got = quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorPolicy{cooldownDays: 0, cap: 20}, never)
	if len(got) != 1 || got[0].ItemID != "q2" {
		t.Fatalf("relaxed ladder should allow q2, got %+v", got)
	}
	// a shown author's count and last-shown never block other authors
	counts["bob"] = 0
	last["bob"] = time.Time{}
	got = quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorPolicy{cooldownDays: 90, cap: 20}, never)
	if len(got) != 1 || got[0].ItemID != "q3" {
		t.Fatalf("expected q3 only, got %+v", got)
	}
}

func TestQuoteDBLadderRelaxesBeforeGivingUp(t *testing.T) {
	pool := []model.Candidate{quoteCandidate("q1", "Alice", "5"), quoteCandidate("q2", "Alice", "4")}
	seen := map[string]bool{"q1": true}
	counts := map[string]int{"alice": 19}
	last := map[string]time.Time{"alice": time.Now().AddDate(0, 0, -1)}
	now := time.Now()
	// base cap 20 allows one more but cooldown 90d blocks; last rungs allow it
	if got := quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorLadder[0], nil); len(got) != 0 {
		t.Fatalf("base rung should block, got %d", len(got))
	}
	if got := quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorLadder[len(quoteDBAuthorLadder)-2], nil); len(got) != 1 {
		t.Fatalf("cooldown-relaxed rung should allow one, got %d", len(got))
	}
	counts["alice"] = 20
	if got := quoteDBEligible(now, pool, seen, counts, last, quoteDBAuthorLadder[len(quoteDBAuthorLadder)-1], nil); len(got) != 1 {
		t.Fatalf("final cap-relaxed rung should allow one, got %d", len(got))
	}
}

func TestQuoteDBWeightPrefersHigherScore(t *testing.T) {
	candidates := []model.Candidate{quoteCandidate("low", "A", "3"), quoteCandidate("high", "B", "5")}
	got := map[string]int{}
	for i := 0; i < 600; i++ {
		choice := weightedQuoteChoice(candidates, newTestRand(int64(i+1)))
		got[choice.ItemID]++
	}
	if got["high"] <= got["low"]*2 {
		t.Fatalf("score 5 should be weighted well above score 3, got %v", got)
	}
}

func newTestRand(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }
