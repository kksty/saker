package store

import (
	"fmt"
	"github.com/kksty/saker/internal/model"
	"strings"
	"time"
)

func (s *Store) CloseGoal(id, reason, instructionRef, runID string) (model.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return model.Goal{}, fmt.Errorf("关闭目标必须写 reason")
	}
	for i := range s.db.Goals {
		g := &s.db.Goals[i]
		if g.ID != id {
			continue
		}
		if g.Closed {
			if g.ClosedReason == reason && g.InstructionRef == instructionRef {
				return detachGoal(*g), nil
			}
			return model.Goal{}, fmt.Errorf("目标已经关闭")
		}
		now := time.Now()
		if err := s.bindGoalInstructionLocked(instructionRef, runID); err != nil {
			return model.Goal{}, err
		}
		g.Closed = true
		g.ClosedAt = &now
		g.ClosedReason = reason
		g.InstructionRef = instructionRef
		g.CreatedByRun = runID
		g.UpdatedBy = strings.TrimSpace(runID)
		if g.UpdatedBy == "" {
			g.UpdatedBy = "operator"
		}
		_, docChanged := s.syncTaskDocumentToCurrentGoalLocked(g.UpdatedBy)
		kinds := []string{"goal", "message"}
		if docChanged {
			kinds = append(kinds, "document")
		}
		if err := s.flush(kinds...); err != nil {
			return model.Goal{}, err
		}
		return detachGoal(*g), nil
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

func (s *Store) bindGoalInstructionLocked(ref, runID string) error {
	if ref == "" && runID == "" {
		return nil
	}
	for _, r := range s.db.Runs {
		if r.ID == runID && r.Purpose == "commander" && r.Status == model.RunRunning {
			return nil
		}
	}
	return fmt.Errorf("目标变更需要当前指挥官轮次")
}
