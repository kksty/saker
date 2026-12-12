package store

import (
	"sort"
	"time"

	"github.com/kksty/saker/internal/model"
)

// ConcurrentIntent is one other direction that had a run overlapping the window
// in which a fact landed.
type ConcurrentIntent struct {
	IntentID  string    `json:"intent_id"`
	Title     string    `json:"title"`
	StartedAt time.Time `json:"-"`
}

// ConcurrentIntents is the derived time window of one fact and the other
// directions whose runs overlapped it. Nil from DeriveConcurrentIntents means
// the window could not be derived (no declaring run in the ledger).
type ConcurrentIntents struct {
	WindowFrom time.Time
	WindowTo   time.Time
	Intents    []ConcurrentIntent
	Total      int
}

// DeriveConcurrentIntents answers "which other directions had a run while this
// fact was being observed" from a ledger snapshot. It is a read-side derivation:
// it writes nothing, is not part of the claim hash and never bumps the assertion
// version. Overlap is time only — it says nothing about whether the directions
// influenced each other.
//
// The window is [from, to]:
//   - from = min(declaring run's StartedAt, fact time); to = max of the same.
//   - fact time is ObservedAt when recorded, else CreatedAt.
//   - the window is clipped to the declaring run's end when that is earlier.
//   - to < from collapses to from.
//
// The declaring run is SourceRunID, falling back to Invocation.RunID. Without
// either, or with no matching run row, the answer is nil ("cannot tell").
//
// Only a direction's own action on the target counts: the run must name an
// intent and be either an executor run (empty Purpose) or a verifier run (a
// dynamic review replays the target). Commander rounds, report drafts,
// embedding runs and any run without an intent id are tooling around the
// directions, not actions on the target, so they never add an entry. A run that
// started before the window and never ended counts: it was still running.
//
// Another direction counts once when any of its runs satisfies
// StartedAt <= to and (EndedAt is empty or EndedAt > from). The end bound is
// strict: runs are half-open, so one that ends exactly when the window opens is
// over and did not overlap it (the acceptance pins this; touching endpoints are
// not shared time). The declaring run itself and the fact's own intent are
// excluded. Entries are ordered by that run's StartedAt, then by intent id; at
// most six are listed and Total keeps the real count.
func DeriveConcurrentIntents(db DB, f model.Fact) *ConcurrentIntents {
	titles := make(map[string]string, len(db.Intents))
	for _, in := range db.Intents {
		titles[in.ID] = in.Title
	}
	return deriveConcurrentIntents(f, func(yield func(*model.Run)) {
		for i := range db.Runs {
			yield(&db.Runs[i])
		}
	}, func(id string) string { return titles[id] })
}

// ConcurrentIntentsFor is DeriveConcurrentIntents for one fact on the live
// ledger. It computes inside one read lock and copies no table: the single-fact
// read is a hot path, and the derivation reads run rows and a few intent titles
// only. The rule lives in deriveConcurrentIntents, shared with the snapshot
// path, so the two cannot drift.
func (s *Store) ConcurrentIntentsFor(f model.Fact) *ConcurrentIntents {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return deriveConcurrentIntents(f, func(yield func(*model.Run)) {
		for i := range s.db.Runs {
			yield(&s.db.Runs[i])
		}
	}, func(id string) string {
		if in, ok := s.intentLocked(id); ok {
			return in.Title
		}
		return ""
	})
}

// deriveConcurrentIntents is the one implementation. eachRun yields the run rows
// without forcing a copy (a snapshot slice or the live table under its lock);
// titleOf resolves a listed intent's current title.
func deriveConcurrentIntents(f model.Fact, eachRun func(yield func(*model.Run)), titleOf func(string) string) *ConcurrentIntents {
	runID := f.SourceRunID
	if runID == "" && f.Invocation != nil {
		runID = f.Invocation.RunID
	}
	if runID == "" {
		return nil
	}
	var source *model.Run
	eachRun(func(r *model.Run) {
		if source == nil && r.ID == runID {
			source = r
		}
	})
	if source == nil {
		return nil
	}
	factAt := f.CreatedAt
	if f.ObservedAt != nil {
		factAt = *f.ObservedAt
	}
	from, to := source.StartedAt, source.StartedAt
	if factAt.Before(from) {
		from = factAt
	}
	if factAt.After(to) {
		to = factAt
	}
	if source.EndedAt != nil && source.EndedAt.Before(to) {
		to = *source.EndedAt
	}
	if to.Before(from) {
		to = from
	}

	// One entry per direction: the earliest overlapping run is the one that
	// orders the list.
	earliest := map[string]time.Time{}
	eachRun(func(r *model.Run) {
		if !runCountsAsConcurrent(r, source.ID, f.IntentID, from, to) {
			return
		}
		if seen, ok := earliest[r.IntentID]; !ok || r.StartedAt.Before(seen) {
			earliest[r.IntentID] = r.StartedAt
		}
	})
	out := &ConcurrentIntents{WindowFrom: from, WindowTo: to, Intents: []ConcurrentIntent{}}
	for id, started := range earliest {
		out.Intents = append(out.Intents, ConcurrentIntent{IntentID: id, Title: titleOf(id), StartedAt: started})
	}
	sort.Slice(out.Intents, func(i, j int) bool {
		if !out.Intents[i].StartedAt.Equal(out.Intents[j].StartedAt) {
			return out.Intents[i].StartedAt.Before(out.Intents[j].StartedAt)
		}
		return out.Intents[i].IntentID < out.Intents[j].IntentID
	})
	out.Total = len(out.Intents)
	if len(out.Intents) > 6 {
		out.Intents = out.Intents[:6]
	}
	return out
}

// runCountsAsConcurrent is the one rule for "this run is another direction's own
// action overlapping the window". Purpose is the run's use: an executor run has
// none, a verifier run replays the target, and everything else (commander round,
// report draft, embedding) leaves the target alone. A zero StartedAt is a
// damaged row, not an instant.
func runCountsAsConcurrent(r *model.Run, sourceID, factIntentID string, from, to time.Time) bool {
	if r.IntentID == "" || r.StartedAt.IsZero() {
		return false
	}
	if r.Purpose != "" && r.Purpose != "verifier" {
		return false
	}
	if r.ID == sourceID || r.IntentID == factIntentID {
		return false
	}
	if r.StartedAt.After(to) {
		return false
	}
	if r.EndedAt != nil && !r.EndedAt.After(from) {
		return false
	}
	return true
}
