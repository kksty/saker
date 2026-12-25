package lifecycle

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestHasCapacityHonorsTheInstanceLimit(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.projectLimit = 2
		h.maxWorkers = 1
	})
	running := 1
	h.globalRunning = func() int { return running }
	if h.svc.HasCapacity() {
		t.Fatal("project capacity reported free while the instance worker limit was full")
	}
	running = 0
	if !h.svc.HasCapacity() {
		t.Fatal("instance capacity free but HasCapacity still refused")
	}
	gotRunning, gotLimit := h.svc.InstanceCapacity()
	if gotRunning != 0 || gotLimit != 1 {
		t.Fatalf("instance capacity = %d/%d, want 0/1", gotRunning, gotLimit)
	}
}

func TestStartRejectsParkedUnlessExplicitlyReopened(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "parked work")
	if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "operator hold"
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "operator hold"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err == nil {
		t.Fatal("an automatic start claimed a parked direction")
	}
	got, _ := h.store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.ParkReason != "operator hold" {
		t.Fatalf("rejected stale start changed the parked direction: %+v", got)
	}
	if len(h.store.Runs()) != 0 {
		t.Fatal("rejected stale start created a run")
	}
	runID, err := h.svc.StartAllowParked(in.ID, "", "", false, false, "")
	if err != nil || runID == "" {
		t.Fatalf("explicit start after park = %q, %v", runID, err)
	}
	waitChan(t, h.started, "explicit parked start dispatch")
	h.svc.CancelAll()
	waitChan(t, h.stopped, "canceled parked start dispatch")
}
