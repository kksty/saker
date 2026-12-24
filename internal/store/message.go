package store

import (
	"sort"

	"github.com/kksty/saker/internal/model"
)

func (s *Store) MessageByID(id string) (model.Message, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.db.Messages {
		if m.ID == id {
			return m, true
		}
	}
	return model.Message{}, false
}

func (s *Store) Messages(limit int) []model.Message {
	msgs, _ := s.MessagesPage(limit)
	return msgs
}

func (s *Store) MessagesPage(limit int) ([]model.Message, int) {
	return s.MessagesPageWhere(limit, nil)
}

func (s *Store) MessagesPageWhere(limit int, keep func(model.Message) bool) ([]model.Message, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows := make([]model.Message, 0, len(s.db.Messages))
	for _, m := range s.db.Messages {
		if keep == nil || keep(m) {
			rows = append(rows, m)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	total := len(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return rows, total
}
