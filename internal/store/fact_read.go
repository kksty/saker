package store

import (
	"strings"

	"github.com/kksty/saker/internal/model"
)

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
