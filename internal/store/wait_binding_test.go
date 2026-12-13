package store

// The claim is the single place that decides whether a run carries a wait
// result: a satisfied wait becomes a WaitDelivery on the new run, a wait that is
// still registered but not ready leaves the delivery nil. Callers (the dispatch
// archive/receipt bookkeeping) must read that binding instead of treating the
// intent's wait row as if a result already existed.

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
	// Settle run1 without dispatching, the way a handoff or an interruption
	// leaves the direction. CancelCauseActionWait keeps the action row
	// unresolved: an ordinary run update would mark in-flight actions unknown.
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
	// The scheduler moves a waiting direction to pending before it claims the
	// satisfied result; here the wait is still unsatisfied, so the claim must not
	// manufacture one.
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, run1.ID
	}); err != nil {
		t.Fatal(err)
	}

	// The wait is registered but the action has not finished: the claiming run
	// gets no delivery, and the wait is rebound to it as the current condition.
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

	// Once the result exists, the next claim consumes the wait and carries it on
	// the run as a ready delivery.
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
