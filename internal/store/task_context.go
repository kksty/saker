package store

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrContextConflict = errors.New("任务上下文版本或运行所有权已变化")

var ErrContextNotFound = errors.New("意图不存在")

type TaskContext struct {
	Version    uint64   `json:"version"`
	References []string `json:"references"`
	Pins       []string `json:"pins"`
	Entities   []string `json:"entities"`
}

func normalizeContextIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) UpdateTaskContext(id, runID string, c TaskContext) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(id)
	if !ok {
		return model.Intent{}, ErrContextNotFound
	}
	if c.Version != in.ContextVersion {
		return model.Intent{}, ErrContextConflict
	}
	if runID != "" && (in.RunID != runID || in.Status != model.StatusRunning) {
		return model.Intent{}, ErrContextConflict
	}
	references := normalizeContextIDs(c.References)
	pins := normalizeContextIDs(c.Pins)
	if err := s.checkFactRefsLocked(references, pins); err != nil {
		return model.Intent{}, err
	}
	in.ContextFactIDs = references
	in.PinnedFactIDs = pins
	in.InterestEntityRefs = normalizeContextIDs(c.Entities)
	in.ContextVersion++
	in.UpdatedAt = time.Now()
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, err
	}
	return detachIntent(*in), nil
}
