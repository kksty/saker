package api

import (
	"time"

	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
)

// expansionReviewCooldown keeps the open-goal/free-slot review low-frequency.
// The decider debounces bursts; this bounds how often settled work can ask
// the commander to consider expanding.
var expansionReviewCooldown = 10 * time.Minute

// expansionReviewDue reports whether the commander should be asked to review
// expansion. It requires an open goal, an explicitly bounded and free project
// (and instance, when bounded) capacity, and no unsettled intent; existing
// work, stopped/failed intents and pending dispatches have their own wakes.
// Unlimited capacity has no explicit free-slot reading and does not trigger.
func (s *Server) expansionReviewDue(now time.Time) bool {
	if s == nil || s.Store == nil || s.Lifecycle == nil || s.Decider == nil {
		return false
	}
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() || s.Decider.Paused() {
		return false
	}
	open := false
	for _, g := range s.Store.Goals() {
		if !g.Closed && !g.Met {
			open = true
			break
		}
	}
	if !open {
		return false
	}
	running, limit := s.Lifecycle.ProjectCapacity()
	if limit <= 0 || running >= limit {
		return false
	}
	instanceRunning, instanceLimit := s.Lifecycle.InstanceCapacity()
	if instanceLimit > 0 && instanceRunning >= instanceLimit {
		return false
	}
	for _, in := range s.Store.ListIntents() {
		if !model.Settled(in.Status) {
			return false
		}
	}
	s.expansionMu.Lock()
	defer s.expansionMu.Unlock()
	if !s.expansionNext.IsZero() && now.Before(s.expansionNext) {
		return false
	}
	s.expansionNext = now.Add(expansionReviewCooldown)
	return true
}

func (s *Server) maybeWakeForExpansionReview() bool {
	if !s.expansionReviewDue(time.Now()) {
		return false
	}
	s.Decider.Wake(decider.WakeExpansionReview)
	return true
}
