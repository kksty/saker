package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func startAuditWakeObserver(t *testing.T, s *Server) *wakeObserver {
	t.Helper()
	obs := startWakeObserver(t, s)
	select {
	case <-obs.rounds:
		t.Fatal("observer saw a round before the fixture was ready")
	default:
	}
	return obs
}

func consumeInitialRound(t *testing.T, s *Server, obs *wakeObserver) {
	t.Helper()
	s.Decider.Wake("operator")
	select {
	case <-obs.rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("initial commander round did not run")
	}
	time.Sleep(50 * time.Millisecond)
	select {
	case got := <-obs.rounds:
		t.Fatalf("unexpected extra round before the trigger: %q", got.wake)
	default:
	}
}

func expectRound(t *testing.T, obs *wakeObserver, what, wake string, wantPrompt ...string) {
	t.Helper()
	select {
	case got := <-obs.rounds:
		// After a watchdog settle, routeAndDeliver may emit the generic ledger
		// wake while the watchdog wake is queued behind it. Both coalesce into
		// this round; the unowned_result attention asserted below is the
		// substantive contract.
		sameCause := got.wake == wake || (wake == "watchdog" && got.wake == "ledger")
		if wake != "" && !sameCause {
			t.Fatalf("%s round wake = %q, want %q", what, got.wake, wake)
		}
		for _, want := range wantPrompt {
			if !strings.Contains(got.prompt, want) {
				t.Fatalf("%s round prompt lacks %q:\n%.600s", what, want, got.prompt)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no commander round for %s", what)
	}
}

func TestWaitYieldAtCapacityWakesCommanderForDispatchablePending(t *testing.T) {
	for _, cause := range []string{model.CancelCauseActionWait, model.CancelCauseOperatorWait} {
		t.Run(cause, func(t *testing.T) {
			s, _, a := newSteerServer(t)
			s.MaxRuns = 1
			b, err := s.Store.CreateIntent(model.Intent{Title: "等待空槽的待派发意图", Description: "d"})
			if err != nil {
				t.Fatal(err)
			}
			obs := startAuditWakeObserver(t, s)
			consumeInitialRound(t, s, obs)

			inA, _ := s.Store.GetIntent(a.ID)
			if cause == model.CancelCauseActionWait {
				ax, _, err := s.Store.BeginActionOnEntity(a.ID, inA.RunID, "restart-service", "restart service", "job:1", "")
				if err != nil {
					t.Fatalf("begin action: %v", err)
				}
				if _, err := s.Store.RegisterWait(a.ID, inA.RunID, model.Wait{Actions: []string{ax.ID}, Mode: model.WaitAll}); err != nil {
					t.Fatalf("register wait: %v", err)
				}
			} else {
				if _, err := s.Store.RegisterOperatorWait(a.ID, inA.RunID, model.OperatorWait{Request: "login"}); err != nil {
					t.Fatalf("register operator wait: %v", err)
				}
			}
			if err := s.CancelRunWithCause(inA.RunID, cause, "让出执行槽位"); err != nil {
				t.Fatalf("cancel for wait: %v", err)
			}
			waitFor(t, 5*time.Second, func() bool {
				got, ok := s.Store.GetIntent(a.ID)
				return ok && got.Status == model.StatusWaiting
			})
			if n := s.RunningIntentCount(); n != 0 {
				t.Fatalf("capacity held by %d runs after wait yield", n)
			}
			if !s.Lifecycle.HasCapacity() {
				t.Fatal("lifecycle still reports no capacity after wait yield")
			}
			expectRound(t, obs, "wait yield", "dispatch_failed", `"code":"dispatch_failed"`)
			cur, _ := s.Store.GetIntent(b.ID)
			if cur.Status != model.StatusPending {
				t.Fatalf("pending intent was auto-started without a commander decision: %s", cur.Status)
			}
		})
	}
}

func TestIdleWatchdogStopWakesCommanderForOpenGoal(t *testing.T) {
	s, _, a := newSteerServer(t)
	if _, err := s.Store.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
		t.Fatal(err)
	}
	obs := startAuditWakeObserver(t, s)
	consumeInitialRound(t, s, obs)

	s.IdleTimeout = time.Millisecond
	time.Sleep(20 * time.Millisecond)
	s.reapIdle()
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(a.ID)
		return ok && got.Status == model.StatusPending && got.StoppedBy == model.StopActorWatchdog
	})
	expectRound(t, obs, "idle watchdog stop", "watchdog", `"code":"unowned_result"`, `"intent_id":"`+a.ID+`"`)
}

func TestTimeoutStopWakesCommanderForOpenGoal(t *testing.T) {
	s, _, a := newWakeAuditServer(t, 300*time.Millisecond)
	if _, err := s.Store.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
		t.Fatal(err)
	}
	obs := startAuditWakeObserver(t, s)
	consumeInitialRound(t, s, obs)

	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(a.ID)
		return ok && got.Status == model.StatusPending && got.StoppedBy == model.StopActorWatchdog
	})
	expectRound(t, obs, "run timeout stop", "watchdog", `"code":"unowned_result"`, `"intent_id":"`+a.ID+`"`)
}

func newWakeAuditServer(t *testing.T, timeout time.Duration) (*Server, *blockingExec, model.Intent) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = timeout
	in, err := st.CreateIntent(model.Intent{Title: "超时运行", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	t.Cleanup(func() { teardownRuns(t, s) })
	return s, ex, in
}
