package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func runsOf(t *testing.T, st *store.Store, intentID string) []model.Run {
	t.Helper()
	out := []model.Run{}
	for _, r := range st.Runs() {
		if r.IntentID == intentID {
			out = append(out, r)
		}
	}
	return out
}

func TestWatchdogCancelRedispatchesSameIntent(t *testing.T) {
	s, ex, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseWatchdog, "静默 15m"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(runsOf(t, s.Store, in.ID)) == 2 })
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusRunning {
		t.Fatalf("intent after redispatch = %s, want running", got.Status)
	}
	runs := runsOf(t, s.Store, in.ID)
	if runs[1].AutoRedispatchedFrom != runs[0].ID {
		t.Fatalf("successor %s has no durable source link to %s", runs[1].ID, runs[0].ID)
	}
	stopRunning(t, s)
}

func TestOperatorCancelDoesNotRedispatch(t *testing.T) {
	s, ex, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRun(live.RunID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked && got.StoppedBy == model.StopActorOperator
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(runsOf(t, s.Store, in.ID)); n != 1 {
		t.Fatalf("runs after an operator cancel = %d, want 1", n)
	}
	if n := len(ex.requests()); n != 1 {
		t.Fatalf("executor calls after an operator cancel = %d, want 1", n)
	}
}

func TestRedispatchStopsAfterThree(t *testing.T) {
	s, _, in := newSteerServer(t)
	for i := 0; i < maxRedispatches; i++ {
		want := i + 2
		live, _ := s.Store.GetIntent(in.ID)
		if err := s.CancelRunWithCause(live.RunID, model.CancelCauseWatchdog, "静默 15m"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, func() bool { return len(runsOf(t, s.Store, in.ID)) == want })
	}
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseWatchdog, "静默 15m"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status != model.StatusRunning
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(runsOf(t, s.Store, in.ID)); n != maxRedispatches+1 {
		t.Fatalf("runs = %d, want %d (original + %d restarts)", n, maxRedispatches+1, maxRedispatches)
	}
}

func TestRedispatchBudgetIgnoresRestartCycles(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	in, err := st.CreateIntent(model.Intent{Title: "重启不花预算", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	for cycle := 1; cycle <= maxRedispatches+1; cycle++ {
		s.paused.Store(true)
		live, _ := s.Store.GetIntent(in.ID)
		if err := s.CancelRunWithCause(live.RunID, model.CancelCauseRestart, "换 exe 停项目"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, func() bool {
			got, ok := s.Store.GetIntent(in.ID)
			return ok && got.Status == model.StatusPending
		})
		s.paused.Store(false)
		s.redispatchInterrupted()
		want := cycle + 1
		waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == want })
	}
	if got := len(runsOf(t, s.Store, in.ID)); got != maxRedispatches+2 {
		t.Fatalf("runs = %d, want %d (original + %d resume cycles)", got, maxRedispatches+2, maxRedispatches+1)
	}
	stopRunning(t, s)
}

func TestPausedProjectDoesNotRedispatch(t *testing.T) {
	s, _, in := newSteerServer(t)
	s.paused.Store(true)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseWatchdog, "静默 15m"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status != model.StatusRunning
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(runsOf(t, s.Store, in.ID)); n != 1 {
		t.Fatalf("runs while paused = %d, want 1", n)
	}
}

func TestResumeRedispatchesRestartCanceled(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	in, err := st.CreateIntent(model.Intent{Title: "重启中断", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	s.paused.Store(true)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseRestart, "进程重启对账"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusPending
	})
	time.Sleep(150 * time.Millisecond)
	if n := len(runsOf(t, s.Store, in.ID)); n != 1 {
		t.Fatalf("runs while paused = %d, want 1", n)
	}
	s.paused.Store(false)
	s.redispatchInterrupted()
	waitFor(t, 5*time.Second, func() bool { return len(runsOf(t, s.Store, in.ID)) == 2 })
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	stopRunning(t, s)
}

func stopRunning(t *testing.T, s *Server) {
	t.Helper()
	teardownRuns(t, s)
}

func TestWatchdogRedispatchSkipsUnknownExternalAction(t *testing.T) {
	s, ex, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	action, _, err := s.Store.BeginAction(in.ID, live.RunID, "fixture-key", "fixture action", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseWatchdog, "fixture cancellation"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		run, _ := s.Store.GetRun(live.RunID)
		return run.RedispatchDisposition != nil
	})
	run, _ := s.Store.GetRun(live.RunID)
	got, _ := s.Store.GetAction(action.ID)
	if run.RedispatchDisposition.State != "skipped" || !strings.Contains(run.RedispatchDisposition.Reason, action.ID) ||
		got.State != model.ActionUnknown || len(runsOf(t, s.Store, in.ID)) != 1 || len(ex.requests()) != 1 {
		t.Fatalf("unconfirmed action was not held for review: run=%+v action=%+v", run, got)
	}
}
