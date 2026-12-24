package api

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestParkRunningIntentStopsRunAndSettlesParked(t *testing.T) {
	s, _, in := newSteerServer(t)
	const reason = "目标被新方向取代"
	if _, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator); err != nil {
		t.Fatalf("park of a running intent refused: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked
	})
	got, _ := s.Store.GetIntent(in.ID)
	if got.StoppedBy != model.StopActorOperator || got.StoppedReason != reason || got.ParkReason != reason || got.ClaimedBy != "" {
		t.Fatalf("parked intent = by:%q reason:%q park:%q claimed:%q, want the operator's written reason",
			got.StoppedBy, got.StoppedReason, got.ParkReason, got.ClaimedBy)
	}
	if got.Attempts != 0 {
		t.Fatalf("attempts = %d, want the cancelled park uncounted", got.Attempts)
	}
	runs := s.Store.Runs()
	if len(runs) != 1 {
		t.Fatalf("park produced %d runs, want 1", len(runs))
	}
	if runs[0].Status != model.RunCanceled || runs[0].CancelCause != model.CancelCausePark {
		t.Fatalf("run = %s/%s, want canceled by park", runs[0].Status, runs[0].CancelCause)
	}
	if runs[0].ExitReason != reason {
		t.Fatalf("exit_reason = %q, want the park reason as written", runs[0].ExitReason)
	}

	reopened, err := s.ReopenIntent(in.ID)
	if err != nil {
		t.Fatalf("reopen a parked direction: %v", err)
	}
	if reopened.Status != model.StatusPending || reopened.ParkReason != "" ||
		reopened.StoppedBy != "" || reopened.StoppedReason != "" {
		t.Fatalf("reopened intent = %+v, want pending without park or stop fields", reopened)
	}
}
