package store

// NoticeDelivery records that a mechanical fact-notice key was already sent to
// a recipient, while the recipient's route cursor may still be uncommitted.
// It is persisted so a crash between "message sent" and "route cursor saved"
// cannot re-send the same notice as part of a new batch.
type NoticeDelivery struct {
	ID  string `json:"id"`
	To  string `json:"to"`
	Key string `json:"key"`
}

func noticeDeliveryID(to string, notice FactNotice) string {
	return to + "|" + notice.EventID()
}

func (s *Store) UnsentFactNotices(to string, group []FactNotice) []FactNotice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sent := map[string]bool{}
	for _, d := range s.db.NoticeDeliveries {
		if d.To == to {
			sent[d.Key] = true
		}
	}
	if len(sent) == 0 {
		return group
	}
	out := make([]FactNotice, 0, len(group))
	for _, notice := range group {
		if !sent[notice.EventID()] {
			out = append(out, notice)
		}
	}
	return out
}

func (s *Store) MarkFactNoticesSent(to string, group []FactNotice) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[string]bool{}
	for _, d := range s.db.NoticeDeliveries {
		if d.To == to {
			known[d.Key] = true
		}
	}
	added := false
	for _, notice := range group {
		key := notice.EventID()
		if known[key] {
			continue
		}
		s.db.NoticeDeliveries = append(s.db.NoticeDeliveries, NoticeDelivery{
			ID: noticeDeliveryID(to, notice), To: to, Key: key,
		})
		known[key] = true
		added = true
	}
	if !added {
		return nil
	}
	return s.flushNoRev("notice_delivery")
}

func (s *Store) ClearFactNoticesSent(recipients []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear := make(map[string]bool, len(recipients))
	for _, to := range recipients {
		clear[to] = true
	}
	kept := s.db.NoticeDeliveries[:0]
	for _, d := range s.db.NoticeDeliveries {
		if !clear[d.To] {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(s.db.NoticeDeliveries) {
		return nil
	}
	s.db.NoticeDeliveries = kept
	return s.flushNoRev("notice_delivery")
}
