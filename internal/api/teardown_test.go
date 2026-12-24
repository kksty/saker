package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/testutil"
)

func teardownRuns(t *testing.T, s *Server) {
	t.Helper()
	if s == nil || s.Store == nil || s.Lifecycle == nil {
		return
	}
	for _, r := range s.Store.Runs() {
		if r.Status == model.RunRunning {
			_ = s.CancelRun(r.ID)
		}
	}
	if !pollUntil(5*time.Second, s.Lifecycle.RegistryEmpty) {
		t.Errorf("dispatch goroutines still alive 5s after cancellation; the temp dir would race their writes")
	}
	s.obsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.observations))
	for _, cancel := range s.observations {
		cancels = append(cancels, cancel)
	}
	s.obsMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if !pollUntil(5*time.Second, func() bool {
		s.obsMu.Lock()
		defer s.obsMu.Unlock()
		return len(s.observations) == 0
	}) {
		t.Errorf("observation consumers still alive 5s after cancellation; the run journal stays open past the temp dir cleanup")
	}
}

func pollUntil(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

func TestTeardownRunsReleasesSettledRunWriters(t *testing.T) {
	rpc := &nativeSessionRPC{resetAccepted: true}
	srv := testutil.NewServer(t, rpc.handler(t))
	defer srv.Close()
	f := newNativeFixture(t, srv.URL)
	work := filepath.Join(f.server.CaseRoot, f.intent.ID)
	if err := os.MkdirAll(filepath.Join(work, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".saker", "aop-session.json"),
		[]byte(`{"url":"`+srv.URL+`","agent":"local","session":"sess-gone"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.run, _ = f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.SessionID = "sess-gone"
	})
	if _, err := f.server.Store.UpdateIntent(f.intent.ID, func(i *model.Intent) {
		i.Status = model.StatusPending
		i.RunID = f.run.ID
		i.StoppedReason = "运行失败：sess-gone"
	}); err != nil {
		t.Fatal(err)
	}
	f.server.fallbackToFreshSession(f.run.ID, f.intent.ID)
	waitFor(t, 5*time.Second, func() bool { return len(f.exec.requests()) == 1 })
	live, _ := f.server.Store.GetIntent(f.intent.ID)
	newRunID := live.RunID

	teardownRuns(t, f.server)

	if !f.server.Lifecycle.RegistryEmpty() {
		t.Errorf("dispatch goroutines still alive after teardownRuns")
	}
	f.server.obsMu.Lock()
	n := len(f.server.observations)
	f.server.obsMu.Unlock()
	if n != 0 {
		t.Errorf("observation consumers still registered after teardownRuns: %d", n)
	}
	if err := os.Remove(filepath.Join(f.server.DataDir, "runs", newRunID+".jsonl")); err != nil {
		t.Fatalf("run journal still held after teardownRuns: %v", err)
	}
}
