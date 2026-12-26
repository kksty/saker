package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

const (
	DocumentTask        = "task"
	DocumentConstraints = "constraints"
)

var ErrDocumentConflict = fmt.Errorf("文档已被改过")

func ValidDocumentKind(kind string) bool {
	return kind == DocumentTask || kind == DocumentConstraints
}

func (s *Store) Documents() []model.Document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Document, 0, len(s.db.Documents))
	for _, kind := range []string{DocumentConstraints, DocumentTask} {
		for _, d := range s.db.Documents {
			if d.Kind == kind {
				out = append(out, d)
			}
		}
	}
	return out
}

func (s *Store) Document(kind string) (model.Document, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, d := range s.db.Documents {
		if d.Kind == kind {
			return d, true
		}
	}
	return model.Document{}, false
}

func (s *Store) DocumentRevision(kind string, revision uint64) (model.Document, bool) {
	for _, c := range s.History("document", kind) {
		var d model.Document
		if err := json.Unmarshal(c.Value, &d); err != nil {
			continue
		}
		if d.Revision == revision {
			return d, true
		}
	}
	return model.Document{}, false
}

func (s *Store) documentRevisionLocked(kind string) (model.Document, bool) {
	for i := range s.db.Documents {
		if s.db.Documents[i].Kind == kind {
			return s.db.Documents[i], true
		}
	}
	return model.Document{}, false
}

func (s *Store) putDocumentLocked(next model.Document) {
	for i := range s.db.Documents {
		if s.db.Documents[i].Kind == next.Kind {
			s.db.Documents[i] = next
			return
		}
	}
	s.db.Documents = append(s.db.Documents, next)
}

func (s *Store) SaveDocument(expected uint64, kind, text, by string) (model.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidDocumentKind(kind) {
		return model.Document{}, fmt.Errorf("未知文档：%s", kind)
	}
	if strings.TrimSpace(by) == "" {
		return model.Document{}, fmt.Errorf("文档保存必须记录修改人")
	}
	if kind == DocumentTask {
		text = strings.TrimSpace(text)
		if text == "" {
			return model.Document{}, fmt.Errorf("任务文档不能为空")
		}
	}
	current, found := s.documentRevisionLocked(kind)
	if found && current.Revision != expected {
		return current, ErrDocumentConflict
	}
	if !found && expected != 0 {
		return model.Document{}, ErrDocumentConflict
	}
	if found && current.Text == text {
		return current, nil
	}
	next := model.Document{
		Kind: kind, Revision: expected + 1, Text: text,
		UpdatedAt: time.Now(), UpdatedBy: by,
	}
	s.putDocumentLocked(next)
	var err error
	if kind == DocumentTask {
		s.syncTaskGoalLocked(text, by)
		err = s.flush("document", "goal")
	} else {
		err = s.flushNoRev("document")
	}
	if err != nil {
		return model.Document{}, err
	}
	return next, nil
}

func (s *Store) syncTaskGoalLocked(text, by string) {
	g := s.currentGoalLocked()
	if g == nil {
		s.db.Goals = append(s.db.Goals, model.Goal{
			ID:        s.uniqueIDLocked("g"),
			Statement: text,
			UpdatedBy: by,
			CreatedAt: time.Now(),
		})
		return
	}
	if g.Statement == text && g.Start == "" {
		return
	}
	g.Statement, g.Start = text, ""
	g.UpdatedBy, g.InstructionRef, g.CreatedByRun = by, "", ""
	withdrawGoalReceipt(g)
}

func withdrawGoalReceipt(g *model.Goal) {
	g.Met, g.EvidenceID, g.Note = false, "", ""
	g.From, g.FromClaimVersions, g.CompletedAt = nil, nil, nil
	g.MetByRun, g.ReceiptStale, g.ReceiptChanged = "", false, nil
	g.Coverage = nil
}

func (s *Store) SetGoalQuantifiedTarget(goalID, target, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	target = strings.TrimSpace(target)
	for i := range s.db.Goals {
		g := &s.db.Goals[i]
		if g.ID != goalID {
			continue
		}
		if g.QuantifiedTarget == target {
			return nil
		}
		g.QuantifiedTarget = target
		if strings.TrimSpace(by) != "" {
			g.UpdatedBy = by
		}
		return s.flush("goal")
	}
	return fmt.Errorf("goal %s not found", goalID)
}

func (s *Store) CurrentGoal() (model.Goal, uint64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current := s.currentGoalLocked()
	if current == nil {
		return model.Goal{}, 0, false
	}
	revision := s.records[recordKey("goal", current.ID)].version
	return detachGoal(*current), revision, true
}

func CurrentOpenGoal(goals []model.Goal) *model.Goal {
	var current *model.Goal
	for i := range goals {
		g := &goals[i]
		if !g.Closed && !g.Met && (current == nil || !g.CreatedAt.Before(current.CreatedAt)) {
			current = g
		}
	}
	return current
}

func (s *Store) currentGoalLocked() *model.Goal {
	return CurrentOpenGoal(s.db.Goals)
}

func TaskTextForGoal(g model.Goal) string {
	statement := strings.TrimSpace(g.Statement)
	start := strings.TrimSpace(g.Start)
	switch {
	case start == "" || start == statement:
		return statement
	case statement == "":
		return start
	default:
		return start + "\n\n" + statement
	}
}

func (s *Store) syncTaskDocumentToCurrentGoalLocked(by string) (model.Document, bool) {
	g := s.currentGoalLocked()
	if g == nil {
		return model.Document{}, false
	}
	text := TaskTextForGoal(*g)
	if text == "" {
		return model.Document{}, false
	}
	doc, found := s.documentRevisionLocked(DocumentTask)
	changed := false
	if !found || doc.Text != text {
		doc = model.Document{Kind: DocumentTask, Revision: doc.Revision + 1, Text: text, UpdatedAt: time.Now(), UpdatedBy: strings.TrimSpace(by)}
		if by = strings.TrimSpace(by); by == "" {
			doc.UpdatedBy = "operator"
		}
		s.putDocumentLocked(doc)
		changed = true
	}
	if g.Statement != text || g.Start != "" {
		g.Statement, g.Start = text, ""
		if strings.TrimSpace(by) != "" {
			g.UpdatedBy = strings.TrimSpace(by)
		}
		changed = true
	}
	return doc, changed
}

func (s *Store) GoalRevision(id string) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if r, ok := s.records[recordKey("goal", id)]; ok {
		return r.version
	}
	for _, g := range s.db.Goals {
		if g.ID == id {
			return 1
		}
	}
	return 0
}

func manifestsEqual(a, b *model.CoverageManifest) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	x, y := *a, *b
	x.Revision, y.Revision = 0, 0
	return reflect.DeepEqual(x, y)
}
