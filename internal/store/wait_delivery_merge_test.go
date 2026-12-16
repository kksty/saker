package store

// A run that never confirmed receipt of its wait results leaves a delivery that
// the next claim must carry. A newer satisfied wait registered by that same run
// used to replace the unconfirmed delivery in the next claim: the older result
// disappeared from the delivery chain while its run still read「ready/archived」
// (never settled), and nothing later could redeliver it. The claim now merges
// both result sets into the one delivery it binds.
//
// Boundary: the same external action appearing in both waits is delivered once;
// the older delivery's operator receipt is kept when the newer wait is an action
// wait (the prompt renders both).

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// yieldForWait ends run as a waiting turn and settles the direction the same way
// dispatch does: a canceled action-wait turn is business-done and leaves the
// intent waiting for the condition.
func yieldForWait(t *testing.T, s *Store, intentID, runID string) {
	t.Helper()
	if _, err := s.UpdateRun(runID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseActionWait
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(intentID, runID, model.RunCanceled, model.CancelCauseActionWait); err != nil {
		t.Fatal(err)
	}
}

// moveSatisfiedWaitToPending is what the scheduler does before claiming a wake:
// a waiting direction whose wait became ready is put back on the pending queue.
func moveSatisfiedWaitToPending(t *testing.T, s *Store, intentID, holderRun string) {
	t.Helper()
	if _, err := s.UpdateIntent(intentID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, holderRun
	}); err != nil {
		t.Fatal(err)
	}
}

func TestClaimKeepsUnconfirmedDeliveryWhenANewWaitIsReady(t *testing.T) {
	s, in, run1 := actionFixture(t)

	// Run 1 yields on an external action; the action then completes, so the
	// direction wakes with a result.
	oldAction, _, err := s.BeginAction(in.ID, run1.ID, "old-wait", "旧的等待动作", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterWait(in.ID, run1.ID, model.Wait{Actions: []string{oldAction.ID}, Mode: model.WaitAll}); err != nil {
		t.Fatal(err)
	}
	yieldForWait(t, s, in.ID, run1.ID)
	// The yielded turn no longer owns the action, so the receipt carries no run.
	if _, err := s.ResolveAction(oldAction.ID, 1, model.ActionCompleted, "旧结果", "", ""); err != nil {
		t.Fatal(err)
	}
	moveSatisfiedWaitToPending(t, s, in.ID, run1.ID)

	// Run 2 claims and carries the old result. It never confirms receipt: this
	// is the interrupted / silently failed run whose delivery stays owed.
	_, run2, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if run2.WaitDelivery == nil || run2.WaitDelivery.Status != model.WaitDeliveryReady {
		t.Fatalf("first claim did not bind the ready result: %+v", run2.WaitDelivery)
	}
	if got := run2.WaitDelivery.Wait.Results; len(got) != 1 || got[0].Result != "旧结果" {
		t.Fatalf("first claim results = %+v", got)
	}

	// The same direction registers a second wait during run 2, and that wait
	// becomes ready before the next claim. Without the merge the older result
	// would be replaced: run 2's delivery is still unconfirmed.
	newAction, _, err := s.BeginAction(in.ID, run2.ID, "new-wait", "新的等待动作", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterWait(in.ID, run2.ID, model.Wait{Actions: []string{newAction.ID}, Mode: model.WaitAll}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveAction(newAction.ID, 1, model.ActionCompleted, "新结果", "", ""); err != nil {
		t.Fatal(err)
	}
	yieldForWait(t, s, in.ID, run2.ID)
	if got, _ := s.GetIntent(in.ID); got.Wait == nil || !got.Wait.WakePending {
		t.Fatalf("fixture did not leave a ready wait: %+v", got.Wait)
	}

	// Run 3 is the next claim: it must carry both the newly ready result and the
	// one run 2 never confirmed.
	brief, run3, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if run3.WaitDelivery == nil || run3.WaitDelivery.Wait == nil {
		t.Fatalf("claim bound no delivery: %+v", run3.WaitDelivery)
	}
	results := run3.WaitDelivery.Wait.Results
	if len(results) != 2 {
		t.Fatalf("delivery results = %+v, want the new result and the unconfirmed old one", results)
	}
	byAction := map[string]string{}
	for _, r := range results {
		byAction[r.ActionID] = r.Result
	}
	if byAction[newAction.ID] != "新结果" || byAction[oldAction.ID] != "旧结果" {
		t.Fatalf("delivery results = %+v, want both actions", results)
	}
	// The prompt reads the brief's wait, so it must carry the same merge.
	if brief.Wait == nil || len(brief.Wait.Results) != 2 {
		t.Fatalf("brief wait = %+v, want both results", brief.Wait)
	}
	// The intent's own wait row was consumed by the claim, as before.
	if got, _ := s.GetIntent(in.ID); got.Wait != nil {
		t.Fatalf("consumed wait stayed on the intent: %+v", got.Wait)
	}
}

// carryWaitResults is the merge itself: duplicate action results are not
// repeated and a carried operator receipt survives when the newer wait is an
// action wait.
func TestCarryWaitResults(t *testing.T) {
	completed := model.WaitResult{ActionID: "a_new", Status: model.ActionCompleted, Result: "新结果"}
	base := &model.Wait{
		Actions: []string{"a_new"},
		Results: []model.WaitResult{completed},
	}
	carried := &model.Wait{
		Operator: &model.OperatorWait{Request: "请准备登录窗口", Response: "已登录"},
		Results: []model.WaitResult{
			completed, // the same settled outcome: one delivery, not two
			{ActionID: "a_old", Status: model.ActionUnknown, Result: "结果未知"},
		},
	}
	carryWaitResults(base, carried)
	if base.Operator == nil || base.Operator.Request != "请准备登录窗口" {
		t.Fatalf("carried operator receipt lost: %+v", base.Operator)
	}
	if len(base.Results) != 2 {
		t.Fatalf("merged results = %+v, want the new result and one carried one", base.Results)
	}
	if base.Results[1].ActionID != "a_old" || base.Results[1].Status != model.ActionUnknown {
		t.Fatalf("carried result = %+v", base.Results[1])
	}
}
