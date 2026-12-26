package store

import (
	"errors"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestRunWriteGuardRejectsLateFactEvidenceAndUpdate(t *testing.T) {
	s, in, run := actionFixture(t)
	guard := RunWriteGuard{IntentID: in.ID, RunID: run.ID, Generation: run.Generation}
	existing, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "已有", Summary: "保持"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseOperator
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseOperator); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFactIfRunCurrent(guard, model.Fact{IntentID: in.ID, Kind: "note", Title: "迟到"}); !errors.Is(err, ErrRunNotCurrent) {
		t.Fatalf("late fact error = %v, want ErrRunNotCurrent", err)
	}
	if n := len(s.ListFacts(in.ID, 0)); n != 1 {
		t.Fatalf("late fact was appended: %d facts", n)
	}
	if _, err := s.UpdateFactIfRunCurrent(existing.ID, guard, func(f *model.Fact) { f.Summary = "迟到修改" }); !errors.Is(err, ErrRunNotCurrent) {
		t.Fatalf("late update error = %v, want ErrRunNotCurrent", err)
	}
	still, _ := s.FactByID(existing.ID)
	if still.Summary != "保持" {
		t.Fatalf("late update changed the fact: %+v", still)
	}
	if _, err := s.AddEvidenceIfRunCurrent(guard, model.Evidence{RunID: run.ID, IntentID: in.ID, URI: "late.txt", Name: "late.txt"}); !errors.Is(err, ErrRunNotCurrent) {
		t.Fatalf("late evidence error = %v, want ErrRunNotCurrent", err)
	}
	if got := len(s.Evidence()); got != 0 {
		t.Fatalf("late evidence was appended: %d", got)
	}
}

func TestRunWriteGuardRejectsWrongGenerationWhileIntentStillRunning(t *testing.T) {
	s, in, run := actionFixture(t)
	guard := RunWriteGuard{IntentID: in.ID, RunID: run.ID, Generation: run.Generation + 1}
	if _, err := s.AddFactIfRunCurrent(guard, model.Fact{IntentID: in.ID, Kind: "note", Title: "错代次"}); !errors.Is(err, ErrRunNotCurrent) {
		t.Fatalf("wrong generation error = %v, want ErrRunNotCurrent", err)
	}
	if got := len(s.ListFacts(in.ID, 0)); got != 0 {
		t.Fatalf("wrong-generation fact written: %d", got)
	}
}

func TestRunWriteGuardRejectsLatePlaybookUpsert(t *testing.T) {
	s, in, run := actionFixture(t)
	guard := RunWriteGuard{IntentID: in.ID, RunID: run.ID, Generation: run.Generation}
	if _, receipt, err := s.UpsertPlaybookReceiptIfRunCurrent(model.Playbook{
		Title: "当前可写", When: "当前 run 仍持有意图", Origin: model.PlaybookFromExecutor,
	}, guard); err != nil || !receipt.Created {
		t.Fatalf("current run playbook upsert = %+v, %v", receipt, err)
	}
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseOperator
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseOperator); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertPlaybookReceiptIfRunCurrent(model.Playbook{
		Title: "迟到打法", When: "旧 run", Origin: model.PlaybookFromExecutor,
	}, guard); !errors.Is(err, ErrRunNotCurrent) {
		t.Fatalf("late playbook error = %v, want ErrRunNotCurrent", err)
	}
	for _, p := range s.Playbooks() {
		if p.Title == "迟到打法" {
			t.Fatalf("late playbook was written: %+v", p)
		}
	}
}
