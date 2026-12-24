package store

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestWaitBindingBindsOnlySatisfiedResults(t *testing.T) {
	s, in, run1 := actionFixture(t)
	action, _, err := s.BeginAction(in.ID, run1.ID, "wait-binding", "fixture action", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterWait(in.ID, run1.ID, model.Wait{Actions: []string{action.ID}, Mode: model.WaitAll}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run1.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseActionWait
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run1.ID, model.RunCanceled, model.CancelCauseActionWait); err != nil {
		t.Fatal(err)
	}
	if cur, _ := s.GetIntent(in.ID); cur.Wait == nil || cur.Wait.WakePending {
		t.Fatalf("fixture wait = %+v, want it still registered and unsatisfied", cur.Wait)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, run1.ID
	}); err != nil {
		t.Fatal(err)
	}

	_, run2, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if run2.WaitDelivery != nil {
		t.Fatalf("unsatisfied wait bound a delivery: %+v", run2.WaitDelivery)
	}
	cur, _ := s.GetIntent(in.ID)
	if cur.Wait == nil || cur.Wait.WakePending || cur.Wait.RegisteredByRun != run2.ID {
		t.Fatalf("wait binding = %+v, want an unready wait rebound to %s", cur.Wait, run2.ID)
	}

	if _, err := s.ResolveAction(action.ID, 1, model.ActionCompleted, "action result 42", "", run2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run2.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseActionWait
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run2.ID, model.RunCanceled, model.CancelCauseActionWait); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, run2.ID
	}); err != nil {
		t.Fatal(err)
	}
	_, run3, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if run3.WaitDelivery == nil || run3.WaitDelivery.Status != model.WaitDeliveryReady {
		t.Fatalf("satisfied wait did not bind a ready delivery: %+v", run3.WaitDelivery)
	}
	if got := run3.WaitDelivery.Wait.Results; len(got) != 1 || got[0].Result != "action result 42" {
		t.Fatalf("delivered results = %+v", got)
	}
	if cur, _ := s.GetIntent(in.ID); cur.Wait != nil {
		t.Fatalf("consumed wait stayed on the intent: %+v", cur.Wait)
	}
}
