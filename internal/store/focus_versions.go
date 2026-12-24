package store

import "fmt"

func (s *Store) FactVersionsAt(v ReadVersion) (map[string]uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	epoch := s.readEpoch
	seq := uint64(0)
	if s.db.Memory != nil {
		epoch, seq = s.db.Memory.Epoch, s.db.Memory.Seq
	}
	if v.Epoch != epoch || v.Seq > seq {
		return nil, fmt.Errorf("cursor_expired: ledger identity or watermark changed")
	}
	out := map[string]uint64{}
	if s.db.Memory == nil {
		return out, nil
	}
	for _, c := range s.db.Memory.History {
		if c.Seq > v.Seq {
			break
		}
		if c.Kind != "fact" || c.Operation == "move" {
			continue
		}
		if c.Operation == "delete" {
			delete(out, c.ID)
			continue
		}
		out[c.ID] = c.Version
	}
	return out, nil
}
