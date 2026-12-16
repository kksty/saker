package store

import (
	"encoding/json"
	"strings"

	"github.com/kksty/saker/internal/model"
)

// FactHistorySnapshot is one atomic read of a fact's current record and its
// version journal. The current record and the journal are copied under the same
// lock so a historical selection cannot pair a version with a different current
// row.
type FactHistorySnapshot struct {
	Fact          model.Fact
	RecordVersion uint64
	Changes       []Change
}

// FactHistorySnapshot returns the current row plus every recorded change for
// one fact. It never writes and never fills a missing history row from the
// current row: callers that request an explicit old version must keep unknown
// as unknown.
func (s *Store) FactHistorySnapshot(id string) (FactHistorySnapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[recordKey("fact", id)]
	if !ok {
		return FactHistorySnapshot{}, false
	}
	out := FactHistorySnapshot{
		Fact:          detachFact(r.value.(model.Fact)),
		RecordVersion: r.version,
	}
	if s.db.Memory == nil {
		return out, true
	}
	for _, c := range s.db.Memory.History {
		if c.Kind != "fact" || c.ID != id {
			continue
		}
		cc := c
		cc.Value = append(json.RawMessage(nil), c.Value...)
		cc.Fields = append([]string(nil), c.Fields...)
		out.Changes = append(out.Changes, cc)
	}
	return out, true
}

// ReadFacts returns detached facts from one committed watermark. A nil version
// captures the current watermark. Callers may pass a text query to prune the
// current snapshot with FTS; historical and projected reads use lexical search.
func (s *Store) ReadFacts(version *ReadVersion, query string) ([]model.Fact, ReadVersion, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	live := s.watermarkLocked()
	v := live
	if version != nil {
		v = *version
		if err := validateReadVersion(v, live); err != nil {
			return nil, v, err
		}
	}
	view, _, err := s.contentViewLocked(v, live)
	if err != nil {
		return nil, v, err
	}
	if v == live && strings.TrimSpace(query) != "" {
		candidates, indexed, err := s.fullTextCandidates(query, false)
		if err != nil {
			return nil, v, err
		}
		if indexed {
			terms := strings.Fields(strings.ToLower(query))
			out := make([]model.Fact, 0, len(candidates))
			for _, f := range view.Facts {
				if _, match := candidates[f.ID]; match || containsFactIDTerm(f.ID, terms) {
					out = append(out, detachFact(f))
				}
			}
			return out, v, nil
		}
	}
	out := make([]model.Fact, len(view.Facts))
	for i, f := range view.Facts {
		out[i] = detachFact(f)
	}
	return out, v, nil
}

func containsFactIDTerm(id string, terms []string) bool {
	id = strings.ToLower(id)
	for _, term := range terms {
		if strings.Contains(id, term) {
			return true
		}
	}
	return false
}
