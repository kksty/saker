package store

import (
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// Model boundary: the run ID is retained after settlement for history. It
// alone must never let a delayed callback overwrite a later operator decision,
// or refund the same attempt twice. Waiting has a separate receipt transition
// exercised in cancel_settlement_test.go.
func TestSettlementModelReplay(t *testing.T) {
	type event struct{ result, cause, after string }
	events := []event{
		{model.RunDone, "", model.StatusDone},
		{model.RunFailed, "", model.StatusPending},
		{model.RunCanceled, model.CancelCausePark, model.StatusParked},
		{model.RunCanceled, model.CancelCauseSteer, model.StatusPending},
	}
	for _, first := range events {
		t.Run(first.result+"_"+first.cause, func(t *testing.T) {
			s := open(t)
			defer s.Close()
			in, err := s.CreateIntent(model.Intent{Title: "结算重放"})
			if err != nil {
				t.Fatal(err)
			}
			// Replay every terminal event at each quiescent state. A stale event must not change even UpdatedAt.
			check := func(id string, want string) {
				t.Helper()
				before, ok := s.GetIntent(in.ID)
				if !ok || before.Status != want {
					t.Fatalf("expected %s, got %s", want, before.Status)
				}
				for _, next := range events {
					got, err := s.SettleIntentForRun(in.ID, id, next.result, next.cause)
					after, _ := s.GetIntent(in.ID)
					if err != nil || !got.Stale || got.Wake || got.Status != want || !reflect.DeepEqual(before, after) {
						t.Fatalf("%s + late %s/%s => %s, stale=%t err=%v", want, next.result, next.cause, after.Status, got.Stale, err)
					}
				}
			}
			_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.SettleIntentForRun(in.ID, run.ID, first.result, first.cause); err != nil {
				t.Fatal(err)
			}
			check(run.ID, first.after)
			if first.after == model.StatusParked {
				if _, err = s.ReopenIntent(in.ID); err != nil {
					t.Fatal(err)
				}
				check(run.ID, model.StatusPending)
			}
		})
	}
}

// No run can legitimately have finished for a never-dispatched intent.
func TestNeverStartedIntentRejectsCompletion(t *testing.T) {
	s := open(t)
	defer s.Close()
	in, err := s.CreateIntent(model.Intent{Title: "无来源的回执"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"unrelated", ""} {
		got, err := s.SettleIntentForRun(in.ID, id, model.RunDone)
		if err != nil || !got.Stale || got.Status != model.StatusPending {
			t.Fatalf("id=%q: %+v err=%v", id, got, err)
		}
	}
}

// A failed or unrelated terminal callback could erase an existing wait.
// Only the receipt for this very wait can yield a new pending transition.
func TestSettlementPreservesOpenWait(t *testing.T) {
	s, in := operatorStore(t)
	defer s.Close()
	if _, err := s.RegisterOperatorWait(in.ID, in.RunID, model.OperatorWait{Request: "核对文档"}); err != nil {
		t.Fatal(err)
	}
	if out, err := s.SettleIntentForRun(in.ID, in.RunID, model.RunDone); err != nil || out.Status != model.StatusWaiting {
		t.Fatalf("%+v %v", out, err)
	}
	before, _ := s.GetIntent(in.ID)
	for _, result := range []string{model.RunFailed, model.RunCanceled, model.RunDone} {
		out, err := s.SettleIntentForRun(in.ID, in.RunID, result, model.CancelCauseActionWait)
		after, _ := s.GetIntent(in.ID)
		if err != nil || !out.Stale || !reflect.DeepEqual(before, after) {
			t.Fatalf("wait changed on %s: %+v %v", result, out, err)
		}
	}
}

// Recovery has a distinct unknown outcome when a running row lost its run.
// Rejecting all empty IDs would leave that row stuck indefinitely.
func TestSettlementRecoversMissingRun(t *testing.T) {
	s, in := operatorStore(t)
	defer s.Close()
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = "" }); err != nil {
		t.Fatal(err)
	}
	out, err := s.SettleIntentForRun(in.ID, "", "")
	if err != nil || out.Stale || out.Status != model.StatusPending {
		t.Fatalf("orphan: %+v %v", out, err)
	}
}
