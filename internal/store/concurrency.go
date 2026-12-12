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
// fact was being observed" from the run rows alone. It is a read-side
// derivation: it writes nothing, is not part of the claim hash and never bumps
// the assertion version. Overlap is time only — it says nothing about whether
// the directions influenced each other.
//
// The window is [from, to]:
//   - from = min(declaring run's StartedAt, fact time); to = max of the same.
//   - fact time is ObservedAt when recorded, else CreatedAt.
//   - the window is clipped to the declaring run's end when that is earlier.
//   - to < from collapses to from.
//
// The declaring run is SourceRunID, falling back to Invocation.RunID. Without
// either, or with no matching run row, the answer is derived: nil.
//
// Another direction counts once when any of its runs satisfies
// StartedAt <= to and (EndedAt is empty or EndedAt > from). The end bound is
// strict: runs are half-open, so one that ends exactly when the window opens is
// over and did not overlap it (the acceptance pins this; touching endpoints are
// not shared time). Its intent id must differ from the fact's IntentID. Entries
// are ordered by that run's StartedAt, then by intent id; at most six are listed
// and Total keeps the real count.
func DeriveConcurrentIntents(db DB, f model.Fact) *ConcurrentIntents {
	runID := f.SourceRunID
	if runID == "" && f.Invocation != nil {
		runID = f.Invocation.RunID
	}
	if runID == "" {
		return nil
	}
	var source *model.Run
	for i := range db.Runs {
		if db.Runs[i].ID == runID {
			source = &db.Runs[i]
			break
		}
	}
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
	for i := range db.Runs {
		r := &db.Runs[i]
		if r.IntentID == f.IntentID {
			continue
		}
		if r.StartedAt.After(to) {
			continue
		}
		if r.EndedAt != nil && !r.EndedAt.After(from) {
			// Half-open intervals: a run that ended exactly when the window
			// opened is over, not concurrent.
			continue
		}
		if seen, ok := earliest[r.IntentID]; !ok || r.StartedAt.Before(seen) {
			earliest[r.IntentID] = r.StartedAt
		}
	}
	titles := make(map[string]string, len(db.Intents))
	for _, in := range db.Intents {
		titles[in.ID] = in.Title
	}
	out := &ConcurrentIntents{WindowFrom: from, WindowTo: to, Intents: []ConcurrentIntent{}}
	for id, started := range earliest {
		out.Intents = append(out.Intents, ConcurrentIntent{IntentID: id, Title: titles[id], StartedAt: started})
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
