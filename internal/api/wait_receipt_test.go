package api

// The run's delivery node has three states, and「received」is the receipt that
// stops later claims from redelivering the result. Dispatch used to set its
// per-run confirmed flag before the ledger write, so a failed write left the
// flag true while the node stayed redeliverable: no later event retried the
// write, and the next claim handed the same result to a session that had
// already read it. The confirmation helper reports the write's outcome, and the
// caller flips the flag only on success.
//
// Boundary: this pins the helper's contract (write committed -> true, failed
// write -> false and the node stays unconfirmed), not the executor's event
// ordering.

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// claimedReadyDelivery binds a satisfied wait result to a claimed run without
// dispatching it: the state a crash leaves between the claim and the executor's
// first event.
func claimedReadyDelivery(t *testing.T) (*Server, model.Run) {
	t.Helper()
	s, st, in := readyWaitFixture(t, &silentFailingExec{})
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if run.WaitDelivery == nil || run.WaitDelivery.Status != model.WaitDeliveryReady {
		t.Fatalf("fixture did not bind a ready delivery: %+v", run.WaitDelivery)
	}
	return s, run
}

func TestWaitReceiptSuccessMarksDeliveryReceived(t *testing.T) {
	s, run := claimedReadyDelivery(t)
	if !s.confirmWaitDelivery(run.ID) {
		t.Fatal("a committed receipt write was reported as failed")
	}
	got, ok := s.Store.GetRun(run.ID)
	if !ok || got.WaitDelivery == nil || got.WaitDelivery.Status != model.WaitDeliveryReceived || got.WaitDelivery.ReceivedAt == nil {
		t.Fatalf("delivery = %+v, want received with a timestamp", got.WaitDelivery)
	}
}

func TestWaitReceiptWriteFailureKeepsDeliveryUnconfirmed(t *testing.T) {
	s, run := claimedReadyDelivery(t)
	// Close the ledger so the receipt write cannot commit. The failure must be
	// reported, not hidden behind a flag that stops any retry.
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if s.confirmWaitDelivery(run.ID) {
		t.Fatal("a failed receipt write was reported as delivered; the next claim would redeliver a result the executor already read")
	}
	// The in-memory row was restored to the committed state: still ready, so a
	// later claim redelivers instead of losing it.
	if got, ok := s.Store.GetRun(run.ID); ok {
		if got.WaitDelivery == nil || got.WaitDelivery.Status != model.WaitDeliveryReady {
			t.Fatalf("delivery = %+v, want it left at ready", got.WaitDelivery)
		}
		if got.WaitDelivery.ReceivedAt != nil {
			t.Fatalf("a failed write stamped the receipt: %+v", got.WaitDelivery)
		}
	}
}
