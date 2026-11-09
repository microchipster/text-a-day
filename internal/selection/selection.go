// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package selection

import (
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"textaday/internal/model"
)

type History interface {
	SeenAt(streamID, roomID, itemID string) (time.Time, bool)
	SeenFingerprint(streamID, roomID, contentFingerprint string) (time.Time, bool)
	NeverShow(itemID string) bool
	NeverShowFingerprint(streamID, roomID, contentFingerprint string) bool
	FeedbackScore(streamID, roomID, itemID string) float64
}

type Decision struct {
	Pool    string
	Reason  string
	Skipped int
}

type Engine struct {
	rand *rand.Rand
}

type scoredCandidate struct {
	candidate model.Candidate
	score     float64
	seen      bool
	seenAt    time.Time
}

func New(seed int64) *Engine {
	return &Engine{rand: rand.New(rand.NewSource(seed))}
}

func (e *Engine) Pick(now time.Time, streamID, roomID string, candidates []model.Candidate, history History, freshFirst bool, repeatDelay time.Duration) (model.Candidate, Decision, error) {
	return e.pick(now, streamID, roomID, candidates, history, freshFirst, repeatDelay, "", "", false)
}

// PickForward selects first eligible candidate after lastItemID in source order.
// Word streams use this to make daily selection advance predictably.
func (e *Engine) PickForward(now time.Time, streamID, roomID string, candidates []model.Candidate, history History, freshFirst bool, repeatDelay time.Duration, lastItemID string) (model.Candidate, Decision, error) {
	return e.pick(now, streamID, roomID, candidates, history, freshFirst, repeatDelay, "", lastItemID, true)
}

// PickNext selects a different item for an explicit manual advance.
func (e *Engine) PickNext(now time.Time, streamID, roomID string, candidates []model.Candidate, history History, excludedItemID, excludedFingerprint string) (model.Candidate, Decision, error) {
	return e.pick(now, streamID, roomID, candidates, history, true, 0, excludedItemID+"\x00"+excludedFingerprint, "", false)
}

func (e *Engine) pick(now time.Time, streamID, roomID string, candidates []model.Candidate, history History, freshFirst bool, repeatDelay time.Duration, exclusion, lastItemID string, forward bool) (model.Candidate, Decision, error) {
	if len(candidates) == 0 {
		return model.Candidate{}, Decision{}, errors.New("no candidates available")
	}

	eligible := make([]scoredCandidate, 0, len(candidates))
	fresh := make([]scoredCandidate, 0, len(candidates))
	var skipped int
	for _, candidate := range candidates {
		if candidate.ItemID == "" {
			continue
		}
		fingerprint := candidate.Fingerprint()
		if exclusion != "" && candidate.ItemID+"\x00"+fingerprint == exclusion {
			skipped++
			continue
		}
		if history != nil && (history.NeverShow(candidate.ItemID) || (fingerprint != "" && history.NeverShowFingerprint(streamID, roomID, fingerprint))) {
			skipped++
			continue
		}
		seenAt, seen := time.Time{}, false
		if history != nil {
			seenAt, seen = history.SeenAt(streamID, roomID, candidate.ItemID)
			if fingerprint != "" {
				if fingerprintSeenAt, fingerprintSeen := history.SeenFingerprint(streamID, roomID, fingerprint); fingerprintSeen {
					seenAt, seen = fingerprintSeenAt, true
				}
			}
		}
		if seen && repeatDelay > 0 && now.Sub(seenAt) < repeatDelay {
			skipped++
			continue
		}
		s := candidate.Weight
		if history != nil {
			s += history.FeedbackScore(streamID, roomID, candidate.ItemID)
		}
		if s <= 0 {
			s = 1
		}
		item := scoredCandidate{candidate: candidate, score: s, seen: seen, seenAt: seenAt}
		eligible = append(eligible, item)
		if !seen {
			fresh = append(fresh, item)
		}
	}

	if len(eligible) == 0 {
		return model.Candidate{}, Decision{Skipped: skipped}, errors.New("all candidates filtered")
	}
	pool := eligible
	poolName := "eligible"
	if freshFirst && len(fresh) > 0 {
		pool = fresh
		poolName = "fresh"
	}
	if forward && lastItemID != "" {
		eligibleByID := make(map[string]scoredCandidate, len(pool))
		for _, item := range pool {
			eligibleByID[item.candidate.ItemID] = item
		}
		lastIndex := -1
		for i, candidate := range candidates {
			if candidate.ItemID == lastItemID {
				lastIndex = i
				break
			}
		}
		if lastIndex >= 0 {
			for offset := 1; offset <= len(candidates); offset++ {
				candidate := candidates[(lastIndex+offset)%len(candidates)]
				if choice, ok := eligibleByID[candidate.ItemID]; ok {
					return choice.candidate, Decision{Pool: poolName, Reason: fmt.Sprintf("selected next from %s pool", poolName), Skipped: skipped}, nil
				}
			}
		}
		return pool[0].candidate, Decision{Pool: poolName, Reason: fmt.Sprintf("selected first from %s pool", poolName), Skipped: skipped}, nil
	}
	if forward {
		return pool[0].candidate, Decision{Pool: poolName, Reason: fmt.Sprintf("selected first from %s pool", poolName), Skipped: skipped}, nil
	}
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].score == pool[j].score {
			if pool[i].seen == pool[j].seen {
				return pool[i].candidate.ItemID < pool[j].candidate.ItemID
			}
			return !pool[i].seen && pool[j].seen
		}
		return pool[i].score > pool[j].score
	})
	choice, err := weightedChoice(e.rand, pool)
	if err != nil {
		return model.Candidate{}, Decision{Pool: poolName, Skipped: skipped}, err
	}
	return choice.candidate, Decision{Pool: poolName, Reason: fmt.Sprintf("selected from %s pool", poolName), Skipped: skipped}, nil
}

func weightedChoice(r *rand.Rand, pool []scoredCandidate) (scoredCandidate, error) {
	if len(pool) == 0 {
		return scoredCandidate{}, errors.New("empty pool")
	}
	total := 0.0
	for _, item := range pool {
		total += item.score
	}
	if total <= 0 {
		return pool[r.Intn(len(pool))], nil
	}
	roll := r.Float64() * total
	var acc float64
	for _, item := range pool {
		acc += item.score
		if roll <= acc {
			return item, nil
		}
	}
	return pool[len(pool)-1], nil
}
