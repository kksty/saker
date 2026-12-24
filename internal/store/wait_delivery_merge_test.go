package store

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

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

	oldAction, _, err := s.BeginAction(in.ID, run1.ID, "old-wait", "旧的等待动作", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterWait(in.ID, run1.ID, model.Wait{Actions: []string{oldAction.ID}, Mode: model.WaitAll}); err != nil {
		t.Fatal(err)
	}
	yieldForWait(t, s, in.ID, run1.ID)
	if _, err := s.ResolveAction(oldAction.ID, 1, model.ActionCompleted, "旧结果", "", ""); err != nil {
		t.Fatal(err)
	}
	moveSatisfiedWaitToPending(t, s, in.ID, run1.ID)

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
	if brief.Wait == nil || len(brief.Wait.Results) != 2 {
		t.Fatalf("brief wait = %+v, want both results", brief.Wait)
	}
	if got, _ := s.GetIntent(in.ID); got.Wait != nil {
		t.Fatalf("consumed wait stayed on the intent: %+v", got.Wait)
	}
}

func TestCarryWaitResults(t *testing.T) {
	completed := model.WaitResult{ActionID: "a_new", Status: model.ActionCompleted, Result: "新结果"}
	base := &model.Wait{
		Actions: []string{"a_new"},
		Results: []model.WaitResult{completed},
	}
	carried := &model.Wait{
		Operator: &model.OperatorWait{Request: "请准备登录窗口", Response: "已登录"},
		Results: []model.WaitResult{
			completed,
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
