package store

import (
	"errors"
	"fmt"

	"github.com/kksty/saker/internal/model"
)

var ErrFactRefMissing = errors.New("引用的事实不存在")

func (s *Store) checkFactRefsLocked(groups ...[]string) error {
	for _, ids := range groups {
		for _, id := range ids {
			if _, ok := s.records[recordKey("fact", id)]; !ok {
				return fmt.Errorf("%w：%s", ErrFactRefMissing, id)
			}
		}
	}
	return nil
}

func (s *Store) ContextRefsExist(ids []string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.checkFactRefsLocked(ids) == nil
}

func (s *Store) applyInitialContextLocked(in *model.Intent) error {
	in.ContextFactIDs = normalizeContextIDs(in.ContextFactIDs)
	in.PinnedFactIDs = normalizeContextIDs(in.PinnedFactIDs)
	in.InterestEntityRefs = normalizeContextIDs(in.InterestEntityRefs)
	return s.checkFactRefsLocked(in.ContextFactIDs, in.PinnedFactIDs)
}
