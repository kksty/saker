package store

import (
	"cmp"
	"slices"

	"github.com/kksty/saker/internal/model"
)

type EvidenceQuery struct {
	IntentID   string
	RunID      string
	Referenced *bool
	After      string
	Limit      int
}

type EvidencePage struct {
	Evidence   []model.Evidence `json:"evidence"`
	Total      int              `json:"total"`
	TotalBytes int64            `json:"total_bytes"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

// EvidencePage reads evidence and the current fact references under one ledger
// lock. The cursor identifies the last row's sort position even if a later
// fact update changes whether that row matches the filter.
func (s *Store) EvidencePage(q EvidenceQuery) (EvidencePage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var after model.Evidence
	if q.After != "" {
		index := slices.IndexFunc(s.db.Evidence, func(e model.Evidence) bool { return e.ID == q.After })
		if index < 0 {
			return EvidencePage{}, false
		}
		after = s.db.Evidence[index]
	}

	references := make(map[string]bool)
	if q.Referenced != nil {
		for _, fact := range s.db.Facts {
			for _, id := range fact.EvidenceIDs {
				references[id] = true
			}
		}
	}

	page := EvidencePage{Evidence: []model.Evidence{}}
	for _, e := range s.db.Evidence {
		if (q.IntentID != "" && e.IntentID != q.IntentID) ||
			(q.RunID != "" && e.RunID != q.RunID) ||
			(q.Referenced != nil && references[e.ID] != *q.Referenced) {
			continue
		}
		page.Total++
		page.TotalBytes += e.Size
		if q.After == "" || compareEvidence(e, after) > 0 {
			page.Evidence = append(page.Evidence, e)
		}
	}
	slices.SortFunc(page.Evidence, compareEvidence)
	if q.Limit > 0 && len(page.Evidence) > q.Limit {
		page.Evidence = page.Evidence[:q.Limit]
		page.NextCursor = page.Evidence[q.Limit-1].ID
	}
	return page, true
}

func compareEvidence(a, b model.Evidence) int {
	if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
		return order
	}
	return cmp.Compare(a.ID, b.ID)
}
