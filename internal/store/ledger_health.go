package store

import (
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
)

type LedgerHealth struct {
	Records          int `json:"records"`
	LongTitles       int `json:"long_titles"`
	LongSummaries    int `json:"long_summaries"`
	Evidence         int `json:"evidence"`
	Unreferenced     int `json:"unreferenced_evidence"`
	DuplicateDigests int `json:"duplicate_evidence"`
}

func (s *Store) LedgerHealth() LedgerHealth {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := LedgerHealth{Records: len(s.db.Facts), Evidence: len(s.db.Evidence)}
	refs := make(map[string]struct{})
	for i := range s.db.Facts {
		f := &s.db.Facts[i]
		if model.FactTitleLength(f.Kind, f.Title) > model.FactTitleRunes {
			out.LongTitles++
		}
		if utf8.RuneCountInString(f.Summary) > model.FactSummaryRunes {
			out.LongSummaries++
		}
		for _, id := range f.EvidenceIDs {
			refs[id] = struct{}{}
		}
	}
	digests := make(map[string]struct{})
	for i := range s.db.Evidence {
		e := &s.db.Evidence[i]
		if _, used := refs[e.ID]; !used {
			out.Unreferenced++
		}
		if e.Digest != "" {
			if _, exists := digests[e.Digest]; exists {
				out.DuplicateDigests++
			}
			digests[e.Digest] = struct{}{}
		}
	}
	return out
}
