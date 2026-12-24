package api

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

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
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if s.confirmWaitDelivery(run.ID) {
		t.Fatal("a failed receipt write was reported as delivered; the next claim would redeliver a result the executor already read")
	}
	if got, ok := s.Store.GetRun(run.ID); ok {
		if got.WaitDelivery == nil || got.WaitDelivery.Status != model.WaitDeliveryReady {
			t.Fatalf("delivery = %+v, want it left at ready", got.WaitDelivery)
		}
		if got.WaitDelivery.ReceivedAt != nil {
			t.Fatalf("a failed write stamped the receipt: %+v", got.WaitDelivery)
		}
	}
}
