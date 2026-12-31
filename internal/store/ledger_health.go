package store

type LedgerHealth struct {
	Records          int `json:"records"`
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
