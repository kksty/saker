package store

import "github.com/kksty/saker/internal/model"

// NeedsAttention reports whether a goal or a direction still needs a decision.
// It is the one predicate behind both the commander's round gate and the B
// supervisor's completion check: two copies of "is there work left" would let
// the console and the loop disagree about whether an engagement is finished.
//
// A direction in the fixed review phase is deliberately not counted: the phase
// owns its own wake, and waking merely because a review is running makes the
// loop poll a direction it must not act on yet.
func (s *Store) NeedsAttention() bool {
	if s == nil {
		return false
	}
	for _, g := range s.Goals() {
		if !g.Closed && (!g.Met || g.ReceiptStale) {
			return true
		}
	}
	for _, in := range s.ListIntents() {
		switch in.Status {
		case model.StatusPending, model.StatusFailed, model.StatusReviewFailed:
			if !in.Hold {
				return true
			}
		case model.StatusRunning, model.StatusClaimed, model.StatusWaiting:
			return true
		}
	}
	return false
}

// HasReviewing keeps completion from firing while a fixed review phase is still
// running. It does not wake anything; the review completion does.
func (s *Store) HasReviewing() bool {
	if s == nil {
		return false
	}
	for _, in := range s.ListIntents() {
		if in.Status == model.StatusReviewing {
			return true
		}
	}
	return false
}

// WorkFinished is "the engagement the operator chartered is complete": at least
// one goal exists and none is open, with nothing pending or running. A project
// with no goals is deliberately not finished — it may be a fresh engagement the
// operator is still setting up, and pausing it would fight the next click.
func (s *Store) WorkFinished() bool {
	if s == nil || s.NeedsAttention() || s.HasReviewing() {
		return false
	}
	for _, g := range s.Goals() {
		if !g.Closed {
			return true
		}
	}
	return false
}
