package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestPlanAndReconcilePlaybooksOnlyDemoteInvalidStoredConfirmations(t *testing.T) {
	s := open(t)
	srcA := mustVerifiedSource(t, s, "会被更正的来源")
	bookA, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "来源已更正", When: "条件 A", Doc: "旧做法", Origin: model.PlaybookFromExecutor, FromFactIDs: []string{srcA.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	srcB := mustVerifiedSource(t, s, "仍然有效的来源")
	bookB, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "仍然有效", When: "条件 B", Doc: "有效做法", Origin: model.PlaybookFromExecutor, FromFactIDs: []string{srcB.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/note-proof.txt", Name: "note-proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := s.AddFact(model.Fact{Kind: "note", Title: "带原件的线索", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(srcA.ID, func(f *model.Fact) { f.Summary = "来源结论已更正" }); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.db.Playbooks = append(s.db.Playbooks,
		model.Playbook{
			ID: "pb_legacy_clue", Title: "线索来源", When: "线索条件", Doc: "线索做法", Origin: model.PlaybookFromExecutor,
			Status: model.PlaybookConfirmed, FromFactIDs: []string{note.ID},
			FromFactClaims: map[string]uint64{note.ID: note.ClaimVersion},
		},
		model.Playbook{
			ID: "pb_legacy_none", Title: "无来源", When: "无来源条件", Doc: "无来源做法", Origin: model.PlaybookFromExecutor,
			Status: model.PlaybookConfirmed,
		},
	)
	if err := s.flush("playbook"); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()

	prePlanA, _ := s.PlaybookByID(bookA.ID)
	prePlanB, _ := s.PlaybookByID(bookB.ID)
	plan := PlanPlaybookReconcile(s.Snapshot())
	got := map[string]PlaybookReconcileChange{}
	for _, change := range plan {
		got[change.ID] = change
	}
	if len(got) != 3 {
		t.Fatalf("plan = %+v, want 3 stale confirmations", plan)
	}
	for _, id := range []string{bookA.ID, "pb_legacy_clue", "pb_legacy_none"} {
		if got[id].Before != model.PlaybookConfirmed || got[id].After != model.PlaybookCandidate || got[id].Reason == "" {
			t.Fatalf("change %s = %+v", id, got[id])
		}
	}
	if _, changed := got[bookB.ID]; changed {
		t.Fatalf("valid confirmation was scheduled: %+v", got[bookB.ID])
	}
	beforeA, _ := s.PlaybookByID(bookA.ID)
	if beforeA.Status != model.PlaybookConfirmed || len(beforeA.Confirmations) != 1 {
		t.Fatalf("plan mutated the ledger: %+v", beforeA)
	}
	if !beforeA.UpdatedAt.Equal(prePlanA.UpdatedAt) || len(beforeA.Curations) != len(prePlanA.Curations) {
		t.Fatalf("preview changed playbook metadata: updated_at %s -> %s, curations %d -> %d",
			prePlanA.UpdatedAt, beforeA.UpdatedAt, len(prePlanA.Curations), len(beforeA.Curations))
	}
	if beforeB, _ := s.PlaybookByID(bookB.ID); !beforeB.UpdatedAt.Equal(prePlanB.UpdatedAt) || len(beforeB.Curations) != len(prePlanB.Curations) {
		t.Fatalf("preview changed an unaffected playbook: %+v", beforeB)
	}

	applied, err := s.ReconcilePlaybooks()
	if err != nil || len(applied) != 3 {
		t.Fatalf("reconcile applied=%+v err=%v", applied, err)
	}
	afterA, _ := s.PlaybookByID(bookA.ID)
	if afterA.Status != model.PlaybookCandidate || len(afterA.Confirmations) != 1 || afterA.FromFactClaims[srcA.ID] != 1 {
		t.Fatalf("demoted entry lost evidence history: %+v", afterA)
	}
	if !afterA.UpdatedAt.After(beforeA.UpdatedAt) {
		t.Fatalf("demotion did not advance updated_at: %s -> %s", beforeA.UpdatedAt, afterA.UpdatedAt)
	}
	if len(afterA.Curations) != len(beforeA.Curations)+1 {
		t.Fatalf("demotion curation count = %d, want %d: %+v", len(afterA.Curations), len(beforeA.Curations)+1, afterA.Curations)
	}
	curation := afterA.Curations[len(afterA.Curations)-1]
	if curation.Action != PlaybookCurateReconcile || curation.By != playbookReconcileActor || !curation.At.Equal(afterA.UpdatedAt) {
		t.Fatalf("demotion curation = %+v, want reconcile by %s at updated_at", curation, playbookReconcileActor)
	}
	if !strings.Contains(curation.Reason, got[bookA.ID].Reason) {
		t.Fatalf("demotion curation reason = %q, want the planned reason %q", curation.Reason, got[bookA.ID].Reason)
	}
	oldWhen := "旧令牌改写"
	if _, err := s.EditPlaybook(bookA.ID, beforeA.UpdatedAt, "operator", PlaybookEdit{When: &oldWhen}); !errors.Is(err, ErrPlaybookChanged) {
		t.Fatalf("old updated_at still accepted for edit: %v", err)
	}
	if _, err := s.RetirePlaybook(bookA.ID, beforeA.UpdatedAt, "operator", "旧令牌退役"); !errors.Is(err, ErrPlaybookChanged) {
		t.Fatalf("old updated_at still accepted for retire: %v", err)
	}
	afterB, _ := s.PlaybookByID(bookB.ID)
	if afterB.Status != model.PlaybookConfirmed {
		t.Fatalf("valid entry was demoted: %+v", afterB)
	}
	if left := PlanPlaybookReconcile(s.Snapshot()); len(left) != 0 {
		t.Fatalf("reconcile left stale entries: %+v", left)
	}
	if again, err := s.ReconcilePlaybooks(); err != nil || len(again) != 0 {
		t.Fatalf("second reconcile = %+v err=%v", again, err)
	}
	settledA, _ := s.PlaybookByID(bookA.ID)
	if !settledA.UpdatedAt.Equal(afterA.UpdatedAt) || len(settledA.Curations) != len(afterA.Curations) {
		t.Fatalf("no-op reconcile touched metadata: updated_at %s -> %s, curations %d -> %d",
			afterA.UpdatedAt, settledA.UpdatedAt, len(afterA.Curations), len(settledA.Curations))
	}
}
