package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

// Document kinds. The set is closed: a prompt is built from exactly these three,
// and a fourth kind would silently never be injected.
const (
	DocumentScope       = "scope"
	DocumentGoal        = "goal"
	DocumentConstraints = "constraints"
)

var ErrDocumentConflict = fmt.Errorf("文档已被改过")

func ValidDocumentKind(kind string) bool {
	switch kind {
	case DocumentScope, DocumentGoal, DocumentConstraints:
		return true
	}
	return false
}

func detachDocument(d model.Document) model.Document { return d }

// Documents returns the stored revisions in a stable order (constraints, goal,
// scope) so a caller can render them without sorting.
func (s *Store) Documents() []model.Document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Document, 0, len(s.db.Documents))
	for _, kind := range []string{DocumentConstraints, DocumentGoal, DocumentScope} {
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

// DocumentRevision reads one stored revision from the ledger history. The
// history is the audit trail: every save appends a full snapshot, so an old
// version can be read back after a restart without a second table.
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

// SaveDocument writes the next revision of one document. expected is the
// revision the caller read: a mismatch is a conflict, not a silent overwrite —
// two consoles must not race each other into losing an edit.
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

// CurrentGoal returns the earliest open goal and its revision from one ledger read.
// CurrentGoalFrom answers the same question against one snapshot, for readers
// that already hold a store.DB (the task book assembles its sections from the
// snapshot frozen for the run). The rule is the earliest open goal — the row the
// console edits and the commander reads. Nothing outside this function chooses
// which open goal is "the" end.
func CurrentGoalFrom(db DB) (model.Goal, bool) {
	if g := currentGoalIn(db.Goals); g != nil {
		return detachGoal(*g), true
	}
	return model.Goal{}, false
}

// currentGoalIn is the rule over one row list. Callers hold whatever lock their
// copy needs.
func currentGoalIn(goals []model.Goal) *model.Goal {
	var current *model.Goal
	for i := range goals {
		g := &goals[i]
		if !g.Closed && (current == nil || g.CreatedAt.Before(current.CreatedAt)) {
			current = g
		}
	}
	return current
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
	return currentGoalIn(s.db.Goals)
}

// GoalRevision is the revision of the goal document: it is the goal row's own
// version, not a second counter. The goal statement is the only copy, so its
// ledger version is what a console sends back to prove it read the current text.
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

// GoalDocumentHistory lists the goal statement's revisions from the goal row's
// own version journal. The statement is the only copy, so this is the audit
// trail — not a second document row.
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

// SaveGoalDocument writes the goal document: the statement (and optionally the
// start-point and the operator instruction it cites), compared against the goal
// row's own revision. Doing it in two calls would leave a window where the
// statement changed but the revision did not, and the console would then
// overwrite a newer edit without a conflict.
func (s *Store) SaveGoalDocument(expected uint64, goalID, statement, start, instructionRef, runID, by string) (model.Document, error) {
	return s.SaveGoalDocumentWithManifest(expected, goalID, statement, start, instructionRef, runID, by, nil, false)
}

// SaveGoalDocumentWithManifest is SaveGoalDocument with the acceptance
// manifest. manifestSet=false (the document editor, and every caller that does
// not know about manifests) keeps the saved manifest as is; manifestSet=true
// with a nil manifest clears it, and with a manifest replaces it after
// normalization. A manifest whose normalized copy differs from the saved one
// changes the goal like a statement edit does: revision +1 and the stamp
// withdrawn with exactly the fields ReopenGoal clears (met, receipt object,
// stamping run, citations) — while the manifest's own server-owned Revision
// increments only then and never on statement or scope edits.
func (s *Store) SaveGoalDocumentWithManifest(expected uint64, goalID, statement, start, instructionRef, runID, by string, manifest *model.CoverageManifest, manifestSet bool) (model.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveGoalDocumentLocked(expected, goalID, statement, start, instructionRef, runID, by, manifest, manifestSet)
}

// SaveCurrentGoalStatement binds the draft to the current goal under the same
// lock as the revision check. The document editor changes only the statement.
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

// manifestsEqual compares two normalized manifests ignoring Revision (both
// sides are normalized copies with Revision 0 by the time they are compared).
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
		// Resolve the manifest change against the saved row before mutating
		// anything: a normalization failure returns here and writes nothing.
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
			// Who wrote these words, not only which run supplied the instruction:
			// an operator edit clears the run attribution the same way it clears
			// CreatedByRun, so the author of the words is never guessed later.
			g.UpdatedBy = by
			g.CreatedByRun = runID
			changed = true
		}
		if manifestChanged {
			// The manifest is part of the definition the revision guards: the
			// editor signs it like a statement edit, and the receipt a stamp
			// wrote against the older list is withdrawn with the stamp fields
			// below.
			g.CoverageManifest = newManifest
			g.UpdatedBy = by
			g.CreatedByRun = runID
			changed = true
		}
		if changed {
			// Editing the definition withdraws the stamp with exactly the fields
			// ReopenGoal clears: a stamp issued for other words or an older list
			// is not evidence for these, and a stale answer sitting next to
			// "未达成" would read as if the goal were still met. The stamped
			// answer stays on the stamped revision in the history.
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
		// Nothing was written, so the row's version did not move either. Returning
		// current+1 here would hand the console a revision that does not exist.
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
