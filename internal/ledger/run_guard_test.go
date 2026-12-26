package ledger

import (
	"errors"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestApplyDeclarationOwnedRejectsStaleReplayBeforeNoOpReturn(t *testing.T) {
	st := openApplyLedger(t)
	in, err := st.CreateIntent(model.Intent{Title: "声明守卫"})
	if err != nil {
		t.Fatal(err)
	}
	start := int64(0)
	in, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{Node: "local", DeclarationStart: &start})
	if err != nil {
		t.Fatal(err)
	}
	first := applyLine("guard-1", "第一次", 0)
	if _, err := ApplyDeclarationOwned(st, in.ID, run.ID, run.Generation, first, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDeclarationOwned(st, in.ID, run.ID, run.Generation, first, nil); err != nil {
		t.Fatalf("same-run replay should stay a no-op: %v", err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseOperator
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseOperator); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDeclarationOwned(st, in.ID, run.ID, run.Generation, first, nil); !errors.Is(err, store.ErrRunNotCurrent) {
		t.Fatalf("stale no-op replay error = %v, want ErrRunNotCurrent", err)
	}
}
