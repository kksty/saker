package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var (
	ErrIntentParentNotFound = errors.New("上级意图不存在")
	ErrIntentParentSelf     = errors.New("意图不能成为自己的上级")
	ErrIntentParentCycle    = errors.New("意图的上级关系不能成环")
)

func (s *Store) validateIntentParentLocked(id, parentID string) error {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return nil
	}
	if parentID == id {
		return ErrIntentParentSelf
	}
	seen := map[string]bool{}
	for current := parentID; current != ""; {
		if current == id {
			return ErrIntentParentCycle
		}
		if seen[current] {
			return ErrIntentParentCycle
		}
		seen[current] = true
		in, ok := s.intentLocked(current)
		if !ok {
			return fmt.Errorf("%w：%s", ErrIntentParentNotFound, current)
		}
		current = strings.TrimSpace(in.ParentIntentID)
	}
	return nil
}

func (s *Store) SetIntentParent(id, parentID string) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(id)
	if !ok {
		return model.Intent{}, ErrIntentEditNotFound
	}
	parentID = strings.TrimSpace(parentID)
	if err := s.validateIntentParentLocked(id, parentID); err != nil {
		return detachIntent(*in), err
	}
	if strings.TrimSpace(in.ParentIntentID) == parentID {
		return detachIntent(*in), nil
	}
	in.ParentIntentID = parentID
	in.UpdatedAt = time.Now()
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, err
	}
	return detachIntent(*in), nil
}
