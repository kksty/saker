package lifecycle

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestIdleGuardDoesNotHoldOrCancelReplacementForStaleRun(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "replaced")
	_, old, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.UpdateRun(old.ID, func(r *model.Run) { r.StartedAt = time.Now().Add(-time.Hour) }); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = "replacement" }); err != nil {
		t.Fatal(err)
	}
	canceled := false
	h.svc.cancels[old.ID] = func(error) { canceled = true }
	h.svc.ReapIdle(time.Minute)
	got, _ := h.store.GetIntent(in.ID)
	if got.StoppedBy != "" || got.StoppedReason != "" || got.RunID != "replacement" || canceled {
		t.Fatalf("old idle run affected replacement: stopped_by=%q run=%s oldCanceled=%v", got.StoppedBy, got.RunID, canceled)
	}
}

func TestRecoveryDoesNotApplyStaleSnapshotAfterRunOrStatusChanges(t *testing.T) {
	for _, change := range []string{"replacement", "status"} {
		t.Run(change, func(t *testing.T) {
			h := newHarness(t)
			in := h.createIntent(t, "recovery snapshot")
			observed, _, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			current, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
				if change == "replacement" {
					i.RunID = "replacement"
				} else {
					i.Status = model.StatusParked
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, applied, err := h.svc.recoverInterruptedIntent(observed, true); err != nil || applied {
				t.Fatalf("stale recovery applied: %v %v", applied, err)
			}
			got, _ := h.store.GetIntent(in.ID)
			if got.RunID != current.RunID || got.Status != current.Status || got.Attempts != current.Attempts || got.ClaimedBy != current.ClaimedBy {
				t.Fatalf("stale recovery changed current owner: %+v", got)
			}
		})
	}
}

// The idle guard is the real automatic stop: it must name itself as the stop
// actor, not leave the direction looking like a bare failure.
func TestIdleGuardStampsItsStopActor(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "stuck")
	_, run, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.UpdateRun(run.ID, func(r *model.Run) { r.StartedAt = time.Now().Add(-time.Hour) }); err != nil {
		t.Fatal(err)
	}
	h.svc.cancels[run.ID] = func(error) {}
	h.svc.ReapIdle(time.Minute)
	got, _ := h.store.GetIntent(in.ID)
	if got.StoppedBy != model.StopActorWatchdog || got.StoppedReason == "" {
		t.Fatalf("idle guard stop = by=%q reason=%q", got.StoppedBy, got.StoppedReason)
	}
}
