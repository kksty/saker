package main

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/settings"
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

// The runtime-settings page writes the concurrency defaults; the attached
// server must read the live store on every admission, not a startup snapshot.
// An empty setting inherits the startup flag (ok=false); 0 is a deliberate
// uncapped value and must survive as ok=true.
func TestAttachedServerReadsRuntimeConcurrencySettings(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxWorkers: 4})
	st, err := settings.LoadAt(filepath.Join(t.TempDir(), "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	h.settings = st
	p, err := mgr.Create("runtime-limits", "")
	if err != nil {
		t.Fatal(err)
	}
	k := h.attach(p)
	t.Cleanup(func() { k.cancel() })

	if v, ok := k.srv.InstanceMaxRuns(); ok {
		t.Fatalf("empty max_runs overrode the startup flag: %d", v)
	}
	if v, ok := k.srv.InstanceMaxWorkers(); ok {
		t.Fatalf("empty max_workers overrode the startup flag: %d", v)
	}

	one, zero := 1, 0
	rt := st.RuntimeSettings()
	rt.MaxRuns, rt.MaxWorkers = &one, &zero
	if err := st.SetRuntime(rt); err != nil {
		t.Fatal(err)
	}
	if v, ok := k.srv.InstanceMaxRuns(); !ok || v != 1 {
		t.Fatalf("max_runs = %d, %v; want 1, true", v, ok)
	}
	if v, ok := k.srv.InstanceMaxWorkers(); !ok || v != 0 {
		t.Fatalf("max_workers = %d, %v; want 0, true", v, ok)
	}
}
