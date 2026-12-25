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
	DocumentScope       = "scope"
	DocumentGoal        = "goal"
	DocumentConstraints = "constraints"
)

var ErrDocumentConflict = fmt.Errorf("文档已被改过")

func ValidDocumentKind(kind string) bool {
	switch kind {
	case DocumentTask, DocumentScope, DocumentGoal, DocumentConstraints:
		return true
	}
	return false
}

func detachDocument(d model.Document) model.Document { return d }

func (s *Store) Documents() []model.Document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Document, 0, len(s.db.Documents))
	for _, kind := range []string{DocumentConstraints, DocumentTask, DocumentGoal, DocumentScope} {
		for _, d := range s.db.Documents {
			if d.Kind == kind {
				out = append(out, detachDocument(d))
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
			return detachDocument(d), true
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
	if err := s.flushNoRev("document"); err != nil {
		return model.Document{}, err
	}
	return next, nil
}

// SaveTaskDocument writes the project's single task document and keeps the
// open structured acceptance record on the same text. The structured goal
// still holds completion/evidence state; it is not a second operator-authored
// document.
func (s *Store) SaveTaskDocument(expected uint64, text, by string) (model.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Document{}, fmt.Errorf("任务文档不能为空")
	}
	if strings.TrimSpace(by) == "" {
		return model.Document{}, fmt.Errorf("文档保存必须记录修改人")
	}
	current, found := s.documentRevisionLocked(DocumentTask)
	if found && current.Revision != expected {
		return current, ErrDocumentConflict
	}
	if !found && expected != 0 {
		return model.Document{}, ErrDocumentConflict
	}
	if found && current.Text == text {
		return current, nil
	}
	next := model.Document{Kind: DocumentTask, Revision: expected + 1, Text: text, UpdatedAt: time.Now(), UpdatedBy: by}
	s.putDocumentLocked(next)
	s.syncTaskGoalLocked(text, by)
	if err := s.flush("document", "goal"); err != nil {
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
	g.Met, g.EvidenceID, g.Note = false, "", ""
	g.From, g.FromClaimVersions, g.CompletedAt = nil, nil, nil
	g.MetByRun, g.ReceiptStale, g.ReceiptChanged = "", false, nil
	g.Coverage = nil
}

// MigrateLegacyTaskDocument folds the old "start" and "goal" documents into
// one task document once per project. It leaves the old records in history,
// does not change an already-met goal, and is a no-op after migration.
func (s *Store) MigrateLegacyTaskDocument(defaultScope, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.documentRevisionLocked(DocumentTask); ok {
		return nil
	}
	scope := strings.TrimSpace(defaultScope)
	var legacyUpdated time.Time
	if d, ok := s.documentRevisionLocked(DocumentScope); ok {
		scope = strings.TrimSpace(d.Text)
		legacyUpdated = d.UpdatedAt
	}
	var chosen *model.Goal
	for _, g := range s.db.Goals {
		if g.Closed || g.Met {
			continue
		}
		if chosen == nil || !g.CreatedAt.Before(chosen.CreatedAt) {
			copy := g
			chosen = &copy
		}
	}
	if chosen == nil {
		for i := range s.db.Goals {
			g := &s.db.Goals[i]
			if g.Closed {
				continue
			}
			if chosen == nil || !g.CreatedAt.Before(chosen.CreatedAt) {
				copy := *g
				chosen = &copy
			}
		}
	}
	statement := ""
	goalStart := ""
	if chosen != nil {
		statement = strings.TrimSpace(chosen.Statement)
		goalStart = strings.TrimSpace(chosen.Start)
	}
	parts := make([]string, 0, 3)
	if scope != "" {
		parts = append(parts, scope)
	}
	if goalStart != "" && goalStart != scope && goalStart != statement {
		parts = append(parts, goalStart)
	}
	if statement != "" && statement != scope {
		parts = append(parts, statement)
	}
	text := strings.Join(parts, "\n\n")
	if text == "" {
		return nil
	}
	if strings.TrimSpace(by) == "" {
		by = "operator"
	}
	now := time.Now()
	s.putDocumentLocked(model.Document{Kind: DocumentTask, Revision: 1, Text: text, UpdatedAt: legacyUpdated, UpdatedBy: by})
	if chosen != nil && !chosen.Closed && !chosen.Met {
		for i := range s.db.Goals {
			g := &s.db.Goals[i]
			if g.ID != chosen.ID {
				continue
			}
			g.Statement, g.Start = text, ""
			g.UpdatedBy, g.InstructionRef, g.CreatedByRun = by, "", ""
			g.Met, g.EvidenceID, g.Note = false, "", ""
			g.From, g.FromClaimVersions, g.CompletedAt = nil, nil, nil
			g.MetByRun, g.ReceiptStale, g.ReceiptChanged = "", false, nil
			g.Coverage = nil
			break
		}
	} else if len(s.db.Goals) == 0 {
		s.db.Goals = append(s.db.Goals, model.Goal{ID: s.uniqueIDLocked("g"), Statement: text, UpdatedBy: by, CreatedAt: now})
	}
	return s.flush("document", "goal")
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

func (s *Store) currentGoalLocked() *model.Goal {
	var current *model.Goal
	for i := range s.db.Goals {
		g := &s.db.Goals[i]
		if !g.Closed && !g.Met && (current == nil || !g.CreatedAt.Before(current.CreatedAt)) {
			current = g
		}
	}
	return current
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

// syncTaskDocumentToCurrentGoalLocked keeps the single task document on the
// current open goal. It is called when a goal becomes current (a new goal is
// added, or the previous current goal is completed/closed/reopened).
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

// SyncTaskDocumentToCurrentGoal is used by legacy goal-creation entry points so
// creating a goal never leaves the task document stale.
func (s *Store) SyncTaskDocumentToCurrentGoal(by string) (model.Document, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, changed := s.syncTaskDocumentToCurrentGoalLocked(by)
	if !changed {
		return doc, false, nil
	}
	if err := s.flush("document", "goal"); err != nil {
		return model.Document{}, false, err
	}
	return doc, true, nil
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

func (s *Store) GoalDocumentHistory(goalID string) []model.Document {
	out := []model.Document{}
	for _, c := range s.History("goal", goalID) {
		var g model.Goal
		if err := json.Unmarshal(c.Value, &g); err != nil {
			continue
		}
		out = append(out, model.Document{
			Kind: DocumentGoal, Revision: c.Version, Text: g.Statement,
			UpdatedAt: c.At, UpdatedBy: g.UpdatedBy, GoalID: goalID,
		})
	}
	return out
}

func (s *Store) SaveGoalDocument(expected uint64, goalID, statement, start, instructionRef, runID, by string) (model.Document, error) {
	return s.SaveGoalDocumentWithManifest(expected, goalID, statement, start, instructionRef, runID, by, nil, false)
}

func (s *Store) SaveGoalDocumentWithManifest(expected uint64, goalID, statement, start, instructionRef, runID, by string, manifest *model.CoverageManifest, manifestSet bool) (model.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveGoalDocumentLocked(expected, goalID, statement, start, instructionRef, runID, by, manifest, manifestSet)
}

func (s *Store) SaveCurrentGoalStatement(expected uint64, goalID, statement, by string) (model.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	goal := s.currentGoalLocked()
	if goal == nil || goal.ID != goalID {
		return model.Document{}, ErrDocumentConflict
	}
	if strings.TrimSpace(statement) == goal.Statement {
		return s.saveGoalDocumentLocked(expected, goalID, statement, goal.Start, goal.InstructionRef, goal.CreatedByRun, by, nil, false)
	}
	return s.saveGoalDocumentLocked(expected, goalID, statement, goal.Start, "", "", by, nil, false)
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

func (s *Store) saveGoalDocumentLocked(expected uint64, goalID, statement, start, instructionRef, runID, by string, manifest *model.CoverageManifest, manifestSet bool) (model.Document, error) {
	statement = strings.TrimSpace(statement)
	if statement == "" {
		return model.Document{}, fmt.Errorf("目标文档不能为空")
	}
	if strings.TrimSpace(by) == "" {
		return model.Document{}, fmt.Errorf("文档保存必须记录修改人")
	}
	var current uint64
	if r, ok := s.records[recordKey("goal", goalID)]; ok {
		current = r.version
	}
	if current != expected {
		return model.Document{}, ErrDocumentConflict
	}
	done := false
	changed := false
	var updated model.Goal
	for i := range s.db.Goals {
		g := &s.db.Goals[i]
		if g.ID != goalID {
			continue
		}
		if g.Closed {
			return model.Document{}, fmt.Errorf("目标已关闭")
		}
		definitionChanged := g.Statement != statement || strings.TrimSpace(start) != g.Start || g.InstructionRef != instructionRef
		manifestChanged := false
		var newManifest *model.CoverageManifest
		if manifestSet {
			if manifest == nil {
				manifestChanged = g.CoverageManifest != nil
			} else {
				clean, err := NormalizeCoverageManifest(manifest)
				if err != nil {
					return model.Document{}, err
				}
				if !manifestsEqual(g.CoverageManifest, clean) {
					manifestChanged = true
					newManifest = clean
					if g.CoverageManifest != nil {
						newManifest.Revision = g.CoverageManifest.Revision + 1
					} else {
						newManifest.Revision = 1
					}
				}
			}
		}
		if definitionChanged || manifestChanged {
			if err := s.bindGoalInstructionLocked(instructionRef, runID); err != nil {
				return model.Document{}, err
			}
		}
		if definitionChanged {
			g.Statement, g.Start, g.InstructionRef = statement, strings.TrimSpace(start), instructionRef
			g.UpdatedBy = by
			g.CreatedByRun = runID
			changed = true
		}
		if manifestChanged {
			g.CoverageManifest = newManifest
			g.UpdatedBy = by
			g.CreatedByRun = runID
			changed = true
		}
		if changed {
			g.Met, g.EvidenceID, g.Note = false, "", ""
			g.From, g.FromClaimVersions, g.CompletedAt = nil, nil, nil
			g.ReceiptStale, g.ReceiptChanged = false, nil
			g.Coverage = nil
			g.MetByRun = ""
		}
		updated = detachGoal(*g)
		done = true
		break
	}
	if !done {
		return model.Document{}, fmt.Errorf("goal %s not found", goalID)
	}
	if !changed {
		return model.Document{
			Kind: DocumentGoal, Revision: current, Text: updated.Statement, GoalID: goalID,
		}, nil
	}
	if err := s.flush("goal", "message"); err != nil {
		return model.Document{}, err
	}
	return model.Document{
		Kind: DocumentGoal, Revision: current + 1, Text: updated.Statement,
		UpdatedAt: time.Now(), UpdatedBy: by, GoalID: goalID,
	}, nil
}
