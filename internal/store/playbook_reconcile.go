package store

import (
	"time"

	"github.com/kksty/saker/internal/model"
)

const PlaybookCurateReconcile = "reconcile"

const playbookReconcileActor = "operator"

type PlaybookReconcileChange struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Before string `json:"before"`
	After  string `json:"after"`
	Reason string `json:"reason"`
}

func playbookInvalidReason(p model.Playbook, facts map[string]model.Fact) string {
	if len(p.FromFactIDs) == 0 {
		return "未引用来源事实"
	}
	if problem := p.SourceProblem(facts); problem != "" {
		return problem
	}
	if problem := p.ContentProblem(); problem != "" {
		return problem
	}
	return ""
}

func PlanPlaybookReconcile(db DB) []PlaybookReconcileChange {
	facts := model.FactIndex(db.Facts)
	changes := []PlaybookReconcileChange{}
	for _, p := range db.Playbooks {
		if p.Status != model.PlaybookConfirmed || p.Confirmed(facts) {
			continue
		}
		reason := playbookInvalidReason(p, facts)
		if reason == "" {
			reason = "当前来源或内容不再满足确认条件"
		}
		changes = append(changes, PlaybookReconcileChange{
			ID: p.ID, Title: p.Title, Before: p.Status, After: model.PlaybookCandidate, Reason: reason,
		})
	}
	return changes
}

func (s *Store) ReconcilePlaybooks() ([]PlaybookReconcileChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := PlanPlaybookReconcile(s.db)
	if len(changes) == 0 {
		return changes, nil
	}
	now := time.Now()
	previous := make(map[string]model.Playbook, len(changes))
	for _, change := range changes {
		if idx := s.playbookIndexByIDLocked(change.ID); idx >= 0 {
			previous[change.ID] = detachPlaybook(s.db.Playbooks[idx])
			p := &s.db.Playbooks[idx]
			at := now
			if !at.After(p.UpdatedAt) {
				at = p.UpdatedAt.Add(time.Nanosecond)
			}
			p.Status = model.PlaybookCandidate
			p.UpdatedAt = at
			p.Curations = append(p.Curations, model.PlaybookCuration{
				At:     at,
				By:     playbookReconcileActor,
				Action: PlaybookCurateReconcile,
				Reason: "离线校正：来源或内容不再满足确认条件，confirmed→candidate；" + change.Reason,
			})
		}
	}
	if err := s.flush("playbook"); err != nil {
		for id, old := range previous {
			if idx := s.playbookIndexByIDLocked(id); idx >= 0 {
				s.db.Playbooks[idx] = old
			}
		}
		return nil, err
	}
	return changes, nil
}
