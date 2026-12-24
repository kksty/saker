package store

import (
	"cmp"
	"container/heap"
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
	Evidence   []model.Evidence    `json:"evidence"`
	Total      int                 `json:"total"`
	TotalBytes int64               `json:"total_bytes"`
	NextCursor string              `json:"next_cursor,omitempty"`
	FactIDs    map[string][]string `json:"-"`
}

func (s *Store) EvidenceList() EvidencePage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	page := EvidencePage{
		Evidence: slices.Clone(s.db.Evidence),
		Total:    len(s.db.Evidence),
	}
	for _, row := range page.Evidence {
		page.TotalBytes += row.Size
	}
	s.finishEvidencePage(&page)
	return page
}

func (s *Store) finishEvidencePage(page *EvidencePage) {
	refs := make(map[string][]string, len(page.Evidence))
	for i, row := range page.Evidence {
		page.Evidence[i] = detachEvidence(row)
		refs[row.ID] = nil
	}
	if len(refs) == 0 {
		return
	}
	for _, fact := range s.db.Facts {
		for _, id := range fact.EvidenceIDs {
			if ids, ok := refs[id]; ok && id != "" {
				refs[id] = append(ids, fact.ID)
			}
		}
	}
	for id, ids := range refs {
		slices.Sort(ids)
		refs[id] = slices.Compact(ids)
	}
	page.FactIDs = refs
}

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

	var references map[string]bool
	if q.Referenced != nil {
		references = make(map[string]bool)
		for _, fact := range s.db.Facts {
			for _, id := range fact.EvidenceIDs {
				references[id] = true
			}
		}
	}

	page := EvidencePage{Evidence: []model.Evidence{}}
	var candidates evidencePageHeap
	hasMore := false
	for _, e := range s.db.Evidence {
		if (q.IntentID != "" && e.IntentID != q.IntentID) ||
			(q.RunID != "" && e.RunID != q.RunID) ||
			(q.Referenced != nil && references[e.ID] != *q.Referenced) {
			continue
		}
		page.Total++
		page.TotalBytes += e.Size
		if q.After != "" && compareEvidence(e, after) <= 0 {
			continue
		}
		if q.Limit <= 0 {
			page.Evidence = append(page.Evidence, e)
			continue
		}
		if len(candidates) < q.Limit {
			heap.Push(&candidates, e)
			continue
		}
		hasMore = true
		if compareEvidence(e, candidates[0]) < 0 {
			candidates[0] = e
			heap.Fix(&candidates, 0)
		}
	}
	if len(candidates) > 0 {
		page.Evidence = candidates
	}
	slices.SortFunc(page.Evidence, compareEvidence)
	if hasMore {
		page.NextCursor = page.Evidence[len(page.Evidence)-1].ID
	}
	s.finishEvidencePage(&page)
	return page, true
}

type evidencePageHeap []model.Evidence

func (h evidencePageHeap) Len() int { return len(h) }
func (h evidencePageHeap) Less(i, j int) bool {
	return compareEvidence(h[i], h[j]) > 0
}
func (h evidencePageHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *evidencePageHeap) Push(row any) { *h = append(*h, row.(model.Evidence)) }
func (h *evidencePageHeap) Pop() any {
	rows := *h
	last := len(rows) - 1
	row := rows[last]
	rows[last] = model.Evidence{}
	*h = rows[:last]
	return row
}

func compareEvidence(a, b model.Evidence) int {
	if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
		return order
	}
	return cmp.Compare(a.ID, b.ID)
}
