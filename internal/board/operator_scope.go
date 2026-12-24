package board

import (
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type LateAfterStop struct {
	StopID string    `json:"stop_id"`
	At     time.Time `json:"at"`
}

func OperatorScopeStops(entries []store.OperatorScopeEntry) []store.OperatorScopeEntry {
	out := make([]store.OperatorScopeEntry, 0, len(entries))
	for _, e := range entries {
		if e.Kind == store.OperatorScopeKindStop {
			out = append(out, e)
		}
	}
	return out
}

func LateFactsByFact(facts []model.Fact, entries []store.OperatorScopeEntry) map[string]LateAfterStop {
	stops := OperatorScopeStops(entries)
	out := map[string]LateAfterStop{}
	for _, f := range facts {
		best := -1
		for i := range stops {
			if !stops[i].MatchesLateFact(f) {
				continue
			}
			if best < 0 || stops[i].At.After(stops[best].At) {
				best = i
			}
		}
		if best >= 0 {
			out[f.ID] = LateAfterStop{StopID: stops[best].ID, At: stops[best].At}
		}
	}
	return out
}
