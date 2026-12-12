package api

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/settings"
)

// A project's own cap wins over the runtime setting, which wins over the
// startup flag. All three are read at admission, not cached at construction.
func TestConcurrencyLimitPrecedence(t *testing.T) {
	s, _ := newBindingServer(t)
	s.MaxRuns = 3
	s.MaxWorkers = 4
	runtimeRuns, runtimeWorkers := 2, 5
	s.InstanceMaxRuns = func() (int, bool) { return runtimeRuns, true }
	s.InstanceMaxWorkers = func() (int, bool) { return runtimeWorkers, true }

	projectRuns := 1
	s.Project = &project.Project{Manifest: project.Manifest{MaxRuns: &projectRuns}}
	if got := s.maxRunsLimit(); got != 1 {
		t.Fatalf("project override = %d, want 1", got)
	}

	s.Project = &project.Project{}
	if got := s.maxRunsLimit(); got != runtimeRuns {
		t.Fatalf("runtime override = %d, want %d", got, runtimeRuns)
	}
	if got := s.maxWorkersLimit(); got != runtimeWorkers {
		t.Fatalf("runtime worker cap = %d, want %d", got, runtimeWorkers)
	}

	s.InstanceMaxRuns = func() (int, bool) { return 0, false }
	s.InstanceMaxWorkers = func() (int, bool) { return 0, false }
	if got := s.maxRunsLimit(); got != 3 {
		t.Fatalf("startup max_runs = %d, want 3", got)
	}
	if got := s.maxWorkersLimit(); got != 4 {
		t.Fatalf("startup max_workers = %d, want 4", got)
	}
}

// Saving the runtime limit applies to the next dispatch without a restart: the
// running run is not disturbed, the next one is refused while the cap is 1, and
// clearing the override admits it again.
func TestRuntimeMaxRunsAppliesToTheNextDispatch(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &blockingExec{}
	s.Exec = ex
	s.MaxRuns = 0 // startup default: uncapped
	st, err := settings.LoadAt(filepath.Join(t.TempDir(), "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	s.InstanceMaxRuns = func() (int, bool) {
		rt := st.RuntimeSettings()
		if rt.MaxRuns == nil {
			return 0, false
		}
		return *rt.MaxRuns, true
	}
	defer func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
		time.Sleep(100 * time.Millisecond)
	}()

	first, err := p.Store.CreateIntent(model.Intent{Title: "第一个"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Store.CreateIntent(model.Intent{Title: "第二个"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(first.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })

	// Lower the instance limit to 1 while the first run is live.
	rt := st.RuntimeSettings()
	one := 1
	rt.MaxRuns = &one
	if err := st.SetRuntime(rt); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+second.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("run under the new cap = %d %s, want 409", rec.Code, rec.Body.String())
	}

	// Clearing it restores the inherited (uncapped) startup value immediately.
	rt = st.RuntimeSettings()
	rt.MaxRuns = nil
	if err := st.SetRuntime(rt); err != nil {
		t.Fatal(err)
	}
	rec = call(t, s, http.MethodPost, "/api/intents/"+second.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run after clearing the cap = %d %s, want 202", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
}
