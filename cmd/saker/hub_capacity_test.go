package main

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The commander's capacity line must be the lifecycle's reading, not a copy
// taken when the runner was built: a project-limit edit applies on the next
// round without a restart.
func TestAttachedRunnerReadsCapacityFromLifecycle(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{})
	p, err := mgr.Create("capacity", "")
	if err != nil {
		t.Fatal(err)
	}
	k := h.attach(p)
	t.Cleanup(func() { k.cancel() })
	if k.dec == nil {
		t.Fatal("attach built no decider")
	}
	if k.dec.Capacity == nil {
		t.Fatal("runner has no capacity callback")
	}
	if _, err := p.Store.AddRun(model.Run{IntentID: "in_running"}); err != nil {
		t.Fatal(err)
	}
	running, limit := k.dec.Capacity()
	wantRunning, wantLimit := k.srv.Lifecycle.ProjectCapacity()
	if running != wantRunning || limit != wantLimit {
		t.Fatalf("runner capacity = %d/%d, lifecycle = %d/%d", running, limit, wantRunning, wantLimit)
	}
	if running != 1 {
		t.Fatalf("runner capacity running = %d, want the live run counted", running)
	}
}
