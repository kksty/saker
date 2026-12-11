package api

// Boot-time reattachment: a run recorded as running at startup may belong to a
// harness host that outlived the control plane. The tests here pin the outcomes
// of the one-shot probe (a real terminal, no terminal, a probe error, no session
// to probe, the row-locator fallback, a stop that landed while the run was
// live) and of the takeover observer that follows a host turn which is still
// running (terminal, operator cancel, pause, repeated probe failures, the turn
// timeout and the idle watchdog).

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/ws"
)

// trackedRunFixture is one project with one running intent run and its case.
func trackedRunFixture(t *testing.T) (*Server, *store.Store, model.Intent, model.Run, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "重启前在跑的意图"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	// Real dispatch stamps the node the planned run lands on; StartIntentRun
	// itself only stamps the intent.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Node = "local" }); err != nil {
		t.Fatal(err)
	}
	return s, st, in, run, filepath.Join(s.CaseRoot, in.ID)
}

// writeTrackedSession writes the case marker the executor leaves at turn start.
func writeTrackedSession(t *testing.T, workDir, session, turn string) {
	t.Helper()
	writeTrackedSessionAt(t, workDir, session, turn, "")
}

// writeTrackedSessionAt also pins the committed delivery cursor: a crash after
// the executor committed its cursor but before settlement leaves the pointer
// past the terminal, which the boot probe re-reads from the start.
func writeTrackedSessionAt(t *testing.T, workDir, session, turn, cursor string) {
	t.Helper()
	dir := filepath.Join(workDir, ".saker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := `{"url":"http://host.test","agent":"local","session":"` + session + `","turn":"` + turn + `","cursor":"` + cursor + `"}`
	if err := os.WriteFile(filepath.Join(dir, "aop-session.json"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
}

// shortenReattachPolling makes the takeover observer poll in milliseconds.
func shortenReattachPolling(t *testing.T, d time.Duration) {
	t.Helper()
	old := reattachPollInterval
	reattachPollInterval = d
	t.Cleanup(func() { reattachPollInterval = old })
}

// cleanUpAdopted stops whatever observer a test left running, so a failing
// assertion cannot leak a polling goroutine into the next test.
func cleanUpAdopted(t *testing.T, s *Server) {
	t.Helper()
	t.Cleanup(func() {
		s.CancelAll()
		if !s.WaitIdle(2 * time.Second) {
			t.Errorf("the adopted observer did not stop after cancellation")
		}
	})
}

func assertNoRunningRuns(t *testing.T, st *store.Store) {
	t.Helper()
	for _, run := range st.Runs() {
		if run.Status == model.RunRunning {
			t.Fatalf("run %s is still running after Recover", run.ID)
		}
	}
}

// The host finished the turn before the control plane died: Recover must record
// the real result, persist the trajectory pointer, and not start another run.
func TestRecoverSettlesAFinishedTrackedRunFromTheHostTimeline(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")

	probes := 0
	s.ReplayTrackedSession = func(_ context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		if loc.Session != "sess-1" || loc.Turn != "turn-1" {
			t.Errorf("probe locator = %+v, want the case marker's session/turn", loc)
		}
		if loc.Node != "local" {
			t.Errorf("probe node = %q, want the run's node", loc.Node)
		}
		return executor.Result{
			Events: 5, StopReason: "completed", Tokens: 5715,
			InputTokens: 4000, OutputTokens: 1715, UsageKnown: true, UsageRequests: 1,
		}, true, "cursor-9", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 1 {
		t.Fatalf("probes = %d, want 1", probes)
	}
	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run disappeared")
	}
	if got.Status != model.RunDone {
		t.Fatalf("run status = %s, want done", got.Status)
	}
	if got.EndedAt == nil {
		t.Fatal("settled run has no end timestamp")
	}
	if got.Tokens != 5715 || !got.Usage.Known {
		t.Fatalf("run usage = %+v tokens %d", got.Usage, got.Tokens)
	}
	if got.SessionID != "sess-1" || got.SessionTurn != "turn-1" || got.SessionCursor != "cursor-9" {
		t.Fatalf("trajectory locator = %q/%q/%q", got.SessionID, got.SessionTurn, got.SessionCursor)
	}
	settled, ok := st.GetIntent(in.ID)
	if !ok {
		t.Fatal("intent disappeared")
	}
	if settled.Status != model.StatusDone {
		t.Fatalf("intent status = %s, want done", settled.Status)
	}
	// No new run was started and nothing is left running for the crash sweep.
	if runs := st.Runs(); len(runs) != 1 {
		t.Fatalf("runs = %d, want the single settled run", len(runs))
	}
	assertNoRunningRuns(t, st)
}

// A turn the harness ended with an error settles as failed; the reason comes
// from the replayed Result, not from a synthesized restart sentence.
func TestRecoverSettlesAFailedTrackedRunFromTheHostTimeline(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")

	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{
			IsError: true, StopReason: "error", Output: "provider_auth: bad key",
		}, true, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunFailed {
		t.Fatalf("run status = %s, want failed", got.Status)
	}
	if !strings.Contains(got.ExitReason, "provider_auth") {
		t.Fatalf("exit reason = %q, want the replayed failure", got.ExitReason)
	}
	if got.StopReason != "error" {
		t.Fatalf("stop reason = %q, want error", got.StopReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending || !strings.Contains(settled.StoppedReason, "运行失败") {
		t.Fatalf("intent = %s/%q, want pending with the failure recorded", settled.Status, settled.StoppedReason)
	}
	assertNoRunningRuns(t, st)
}

// A turn the host reports as canceled is settled canceled, not done: the real
// terminal exists but produced no result, and the direction must stay retryable.
func TestRecoverSettlesAHostCanceledTrackedRunAsCanceled(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")

	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{StopReason: "canceled"}, true, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want canceled/restart", got.Status, got.CancelCause)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
}

// No terminal yet: the row keeps running for ReconcileAfterRestart, which
// cancels it exactly as before this feature existed.
func TestRecoverLeavesUnfinishedTrackedRunToTheCrashSweep(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")

	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{}, false, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 1 {
		t.Fatalf("probes = %d, want 1", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
	if !strings.Contains(got.ExitReason, "进程重启对账") {
		t.Fatalf("exit reason = %q, want the crash sweep's sentence", got.ExitReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
	assertNoRunningRuns(t, st)
}

// An unreachable or unreadable host is not a boot failure and not a
// settlement: the row is left for the crash sweep and Recover still succeeds.
func TestRecoverKeepsRunningWhenTheProbeFails(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")

	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{}, false, "", errors.New("host unreachable")
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("a probe failure must not fail boot: %v", err)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
	assertNoRunningRuns(t, st)
}

// A stop that landed while the run was live is a decision. Settling the host's
// terminal over it would erase the operator's choice, so the row is left to the
// crash sweep, which keeps the stamp.
func TestRecoverDoesNotSettleOverAStopThatLandedWhileRunning(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy = model.StopActorOperator
		i.StoppedReason = "操作员停放"
	}); err != nil {
		t.Fatal(err)
	}
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{StopReason: "completed"}, true, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, a stopped direction must not be settled as done", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending || settled.StoppedBy != model.StopActorOperator {
		t.Fatalf("intent = %s/%q, want pending with the operator stop preserved", settled.Status, settled.StoppedBy)
	}
}

// A lost case marker is not a lost pointer for a continued run: the run row is
// the second durable source, and a continue reuses the previous run's session.
// The probe still runs on that session; its old turn is not a terminal for this
// run (Replay filters by turn), which keeps the fallback safe.
func TestRecoverProbesTheDurableRowLocatorForAContinuedRun(t *testing.T) {
	s, st, in, run, _ := trackedRunFixture(t)
	previous, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(previous.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.SessionID, r.SessionURL, r.SessionAgent = "sess-old", "http://host.test", "local"
		r.SessionTurn, r.SessionCursor = "turn-0", "c0"
	}); err != nil {
		t.Fatal(err)
	}
	// The running run continued the settled one: same trajectory, same session.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.ContinuedFrom = previous.ID }); err != nil {
		t.Fatal(err)
	}
	probes := 0
	cursors := []string{}
	s.ReplayTrackedSession = func(_ context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		cursors = append(cursors, loc.Cursor)
		if loc.Session != "sess-old" || loc.Turn != "turn-0" {
			t.Errorf("probe locator = %+v, want the settled run row's session", loc)
		}
		return executor.Result{}, false, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	// The row locator carries the committed cursor "c0"; with no events after
	// it the boot probe re-reads from the start, so the seam is asked twice.
	if probes != 2 || cursors[0] != "c0" || cursors[1] != "" {
		t.Fatalf("probes = %d cursors = %v, want the cursor read plus the from-the-start read", probes, cursors)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
	assertNoRunningRuns(t, st)
}

// A settled row that this run did not continue is a different trajectory: its
// session must never be probed for this run, or its old terminal could be
// settled onto the wrong run. With no marker there is nothing to probe.
func TestRecoverDoesNotProbeAForeignRowLocator(t *testing.T) {
	s, st, _, run, _ := trackedRunFixture(t)
	foreign, err := st.AddRun(model.Run{IntentID: "other-intent", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(foreign.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.SessionID, r.SessionURL, r.SessionAgent = "sess-other", "http://host.test", "local"
		r.SessionTurn, r.SessionCursor = "turn-9", "c9"
	}); err != nil {
		t.Fatal(err)
	}
	// latestSessionRun is keyed by the case directory's intent id; make the
	// foreign row look like this intent's settled run so only the ownership
	// check can reject it.
	if _, err := st.UpdateRun(foreign.ID, func(r *model.Run) { r.IntentID = run.IntentID }); err != nil {
		t.Fatal(err)
	}
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{StopReason: "completed"}, true, "", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, a foreign row locator must not be used", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
}

// Without a marker or a settled row that carries a locator there is nothing to
// probe; purpose runs (here a commander round) are left to the crash sweep as
// well, because their settlement contract is not an intent run's.
func TestRecoverDoesNotProbeRowsWithoutATrackedSession(t *testing.T) {
	s, st, in, run, _ := trackedRunFixture(t)
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{}, true, "", nil
	}
	commander, err := st.AddRun(model.Run{Purpose: "commander", Node: "local", Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.CommanderDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(s.CommanderDir(), aopexec.SessionInfo{Session: "sess-cmd"}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, want none without a tracked session", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled {
		t.Fatalf("intent run status = %s, want canceled", got.Status)
	}
	if got, _ := st.GetRun(commander.ID); got.Status != model.RunCanceled {
		t.Fatalf("commander run status = %s, want canceled", got.Status)
	}
	if settled, _ := st.GetIntent(in.ID); settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
	assertNoRunningRuns(t, st)
}

// ---- phase 2: takeover of a host turn that is still running ----

// The host session is reachable and has events for this turn, but no terminal
// yet: the observer polls, sees the terminal and settles the real result. The
// row must be left alone by the crash sweep in between.
func TestRecoverAdoptsARunningTurnAndSettlesItsTerminal(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	var calls atomic.Int32
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		if calls.Add(1) == 1 {
			return executor.Result{Events: 1}, false, "c1", nil
		}
		return executor.Result{
			Events: 3, StopReason: "completed", Tokens: 9,
			UsageKnown: true, UsageRequests: 1,
		}, true, "c2", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunDone
	})
	waitFor(t, 5*time.Second, func() bool { return s.WaitIdle(0) })
	if calls.Load() < 2 {
		t.Fatalf("probes = %d, want the adoption probe plus a terminal poll", calls.Load())
	}
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != "" {
		t.Fatalf("adopted run was settled as canceled (%q)", got.CancelCause)
	}
	if got.SessionCursor != "c2" || got.SessionTurn != "turn-1" {
		t.Fatalf("locator = %q/%q, want the polled cursor persisted", got.SessionID, got.SessionCursor)
	}
	if got.Tokens != 9 {
		t.Fatalf("tokens = %d, want the polled usage", got.Tokens)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent status = %s, want done", settled.Status)
	}
	assertNoRunningRuns(t, st)
}

// The operator stops an observed run: the existing cancel path fires the
// observer's handle, and the observer settles with the recorded cause instead of
// overwriting it with a replayed outcome.
func TestAdoptedRunSettlesCanceledWhenTheOperatorStopsIt(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	probed := make(chan struct{})
	var once sync.Once
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		once.Do(func() { close(probed) })
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	select {
	case <-probed:
	case <-time.After(5 * time.Second):
		t.Fatal("the takeover probe never ran")
	}
	if err := s.CancelRun(run.ID); err != nil {
		t.Fatalf("operator cancel: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCauseOperator {
		t.Fatalf("cancel cause = %q, want operator", got.CancelCause)
	}
	if !strings.Contains(got.ExitReason, "已取消") {
		t.Fatalf("exit reason = %q, want the operator cancel reason", got.ExitReason)
	}
	// Existing settlement maps an operator cancel (a decision) to parked.
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusParked {
		t.Fatalf("intent status = %s, want parked for an operator stop", settled.Status)
	}
}

// A second recovery while the observer owns the row must not cancel it.
func TestRecoveringAgainLeavesAnAdoptedRunAlone(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if _, err := s.Recover(); err != nil {
		t.Fatalf("second recover: %v", err)
	}
	if n, err := s.ReconcileAfterRestart(context.Background()); err != nil || n != 0 {
		t.Fatalf("reconcile during takeover = %d/%v, want the observer left alone", n, err)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunRunning {
		t.Fatalf("adopted run status = %s, want running", got.Status)
	}
	// Cleanup goes through the same cancel path to settle the observer.
	if err := s.CancelRun(run.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
}

// A project pause cancels the observed run with the existing pause cause; the
// direction returns to pending, not parked.
func TestAdoptedRunSettlesCanceledOnProjectPause(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	probed := make(chan struct{})
	var once sync.Once
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		once.Do(func() { close(probed) })
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	select {
	case <-probed:
	case <-time.After(5 * time.Second):
		t.Fatal("the takeover probe never ran")
	}
	if n := s.CancelProjectWorkWithCause(model.CancelCausePause, "项目暂停"); n != 1 {
		t.Fatalf("pause canceled %d runs, want the adopted one", n)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCausePause || !strings.Contains(got.ExitReason, "项目暂停") {
		t.Fatalf("cancel = %q/%q, want pause with its reason", got.CancelCause, got.ExitReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending after a pause", settled.Status)
	}
}

// A host timeline that cannot be read repeatedly must not leave the row running
// under a blind observer: the observer gives up and settles canceled/restart.
func TestAdoptedRunGivesUpAfterRepeatedProbeFailures(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	var calls atomic.Int32
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		if calls.Add(1) == 1 {
			return executor.Result{Events: 1}, false, "c1", nil
		}
		return executor.Result{}, false, "", errors.New("timeline unavailable")
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("cancel cause = %q, want restart", got.CancelCause)
	}
	if !strings.Contains(got.ExitReason, "读取失败") {
		t.Fatalf("exit reason = %q, want the probe failure recorded", got.ExitReason)
	}
	if calls.Load() < reattachProbeErrorLimit+1 {
		t.Fatalf("probes = %d, want the startup probe plus %d failures", calls.Load(), reattachProbeErrorLimit)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
}

// The dispatch turn timeout still bounds an adopted turn. It settles like the
// live timeout path: canceled/watchdog with the watchdog stamp on the intent, so
// the direction is not immediately redispatched under the same limit.
func TestAdoptedRunSettlesCanceledWhenTheTurnTimeoutExpires(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	s.Timeout = 40 * time.Millisecond
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCauseWatchdog {
		t.Fatalf("cancel cause = %q, want watchdog", got.CancelCause)
	}
	if !strings.Contains(got.ExitReason, "超时") {
		t.Fatalf("exit reason = %q, want the timeout", got.ExitReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending || settled.StoppedBy != model.StopActorWatchdog {
		t.Fatalf("intent = %s/%q, want pending with the watchdog stamp", settled.Status, settled.StoppedBy)
	}
	if !strings.Contains(settled.StoppedReason, "超时") {
		t.Fatalf("stop reason = %q, want the timeout", settled.StoppedReason)
	}
}

// Silence belongs to the idle watchdog, not the observer: with no cursor
// advance the watchdog cancels the adopted run and the observer settles with its
// cause.
func TestAdoptedRunIsStoppedByTheIdleWatchdog(t *testing.T) {
	shortenReattachPolling(t, time.Hour) // no poll can touch the run in this test
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	s.Lifecycle.ReapIdle(10 * time.Millisecond)
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCauseWatchdog || !strings.Contains(got.ExitReason, "守卫取消") {
		t.Fatalf("cancel = %q/%q, want the idle watchdog's cause", got.CancelCause, got.ExitReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending || settled.StoppedBy != model.StopActorWatchdog {
		t.Fatalf("intent = %s/%q, want pending with the watchdog stamp", settled.Status, settled.StoppedBy)
	}
}

// The takeover cannot follow a turn it cannot identify or one that produced no
// events: those rows keep the crash-sweep behavior.
func TestRecoverDoesNotAdoptATurnItCannotFollow(t *testing.T) {
	cases := []struct {
		name  string
		turn  string
		first executor.Result
	}{
		{"no turn id", "", executor.Result{Events: 1}},
		{"no events", "turn-1", executor.Result{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shortenReattachPolling(t, 5*time.Millisecond)
			s, st, in, run, workDir := trackedRunFixture(t)
			writeTrackedSession(t, workDir, "sess-1", tc.turn)
			var calls atomic.Int32
			s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
				calls.Add(1)
				return tc.first, false, "c1", nil
			}
			cleanUpAdopted(t, s)

			if _, err := s.Recover(); err != nil {
				t.Fatalf("recover: %v", err)
			}
			waitFor(t, 5*time.Second, func() bool {
				got, ok := st.GetRun(run.ID)
				return ok && got.Status == model.RunCanceled
			})
			if calls.Load() != 1 {
				t.Fatalf("probes = %d, want only the startup probe (no takeover)", calls.Load())
			}
			got, _ := st.GetRun(run.ID)
			if got.CancelCause != model.CancelCauseRestart {
				t.Fatalf("cancel cause = %q, want the crash sweep's restart", got.CancelCause)
			}
			settled, _ := st.GetIntent(in.ID)
			if settled.Status != model.StatusPending {
				t.Fatalf("intent status = %s, want pending", settled.Status)
			}
		})
	}
}

// A cursor already past the terminal (the executor committed it before the
// crash) needs one read from the start; if that read is a finished turn it is
// settled, and no takeover is registered.
func TestRecoverRereadsFromTheStartWhenTheCursorIsPastTheTerminal(t *testing.T) {
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSessionAt(t, workDir, "sess-1", "turn-1", "c9")
	var calls atomic.Int32
	s.ReplayTrackedSession = func(_ context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
		calls.Add(1)
		if loc.Cursor != "" {
			return executor.Result{}, false, loc.Cursor, nil
		}
		return executor.Result{Events: 2, StopReason: "completed"}, true, "c10", nil
	}
	cleanUpAdopted(t, s)
	// Keep the boot pump out of these tests: a settled pause cancel leaves a
	// retryable direction, and with a nil executor a real dispatch would be a
	// test artifact, not the behavior under test.
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("probes = %d, want the cursor read plus one from-the-start read", calls.Load())
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunDone || got.SessionCursor != "c10" {
		t.Fatalf("run = %s cursor %q, want done with the re-read cursor", got.Status, got.SessionCursor)
	}
}

// stopTurnHost is a minimal AOP node that records CancelTurn and CloseSession
// requests and serves the session timeline ListEvents asks for. The observer's
// give-up path dials the host directly (it has no live turn connection), so
// this is the only way to see that the requests left the control plane. The
// third return counts the websocket dials.
func stopTurnHost(t *testing.T, timeline []*pb.Event) (endpoint string, requests func() (canceled, closed []string), dials func() int) {
	t.Helper()
	var mu sync.Mutex
	var canceled, closed []string
	dialCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cyber.rpc.chat.SessionService/ListEvents" {
			response := &pb.ListEventsResponse{}
			for i, ev := range timeline {
				response.Events = append(response.Events, &pb.EventDelivery{Cursor: "timeline-" + strconv.Itoa(i+1), Event: ev})
			}
			encoded, err := protojson.Marshal(response)
			if err != nil {
				t.Errorf("encode timeline: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(encoded)
			return
		}
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		mu.Lock()
		dialCount++
		mu.Unlock()
		defer conn.Close()
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil {
				continue
			}
			var message pb.ProtocolMessage
			if env.Payload.UnmarshalTo(&message) != nil {
				continue
			}
			var reply *pb.ProtocolMessage
			if req := message.GetCancelTurnRequest(); req != nil {
				mu.Lock()
				canceled = append(canceled, req.GetSessionId()+"/"+req.GetTurnId())
				mu.Unlock()
				reply = &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CancelTurnResponse{CancelTurnResponse: &pb.CancelTurnResponse{}}}
			}
			if req := message.GetCloseSessionRequest(); req != nil {
				mu.Lock()
				closed = append(closed, req.GetSessionId())
				mu.Unlock()
				reply = &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CloseSessionResponse{CloseSessionResponse: &pb.CloseSessionResponse{}}}
			}
			if reply == nil {
				continue
			}
			payload, _ := anypb.New(reply)
			frame, _ := proto.Marshal(&pb.Envelope{Id: "stop-reply", ReplyTo: env.Id, Payload: payload})
			_ = conn.WriteBinary(frame)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() ([]string, []string) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(canceled), slices.Clone(closed)
		}, func() int {
			mu.Lock()
			defer mu.Unlock()
			return dialCount
		}
}

// Settling a stopped observer must also stop the turn on the host: the ledger
// row alone would leave the harness burning tokens for a result that was already
// abandoned.
func TestAdoptedRunCancelsTheHostTurnWhenStopped(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	endpoint, requests, _ := stopTurnHost(t, nil)
	s.Exec = probeHostExec{
		Executor: &aopexec.Executor{BaseURL: endpoint, Token: "token", Agent: "local"},
		endpoint: endpoint, token: "token", agent: "local",
	}
	probed := make(chan struct{})
	var once sync.Once
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		once.Do(func() { close(probed) })
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	select {
	case <-probed:
	case <-time.After(5 * time.Second):
		t.Fatal("the takeover probe never ran")
	}
	if err := s.CancelRun(run.ID); err != nil {
		t.Fatalf("operator cancel: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	waitFor(t, 5*time.Second, func() bool {
		canceled, _ := requests()
		return slices.Contains(canceled, "sess-1/turn-1")
	})
}

// Canceling the host turn does not end the subagents the session still has
// running: the harness ends those with the parent session, and a stopped run is
// not followed by another turn that would read them. The observer keeps no
// child observation of its own, so it reads them off the session's timeline.
// Only the ones still working are ended; one that finished its turn stays.
//
// The cancel and the children sweep share one dial. Dialing separately (the
// retired behavior) meant a stop made two connections, and a host that was
// already gone logged the same 「接续观察请求宿主时无法拨号」 twice per stop.
func TestAdoptedRunStopEndsTheSubagentsTheSessionStillRuns(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, "sess-1", "turn-1")
	timeline := []*pb.Event{
		{SessionId: "sess-1", TurnId: "turn-old", Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: "call-working", Name: "subagent", Kind: "subagent"}}},
		{SessionId: "child-working", Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{ParentSessionId: "sess-1", ParentToolCallId: "call-working"}}},
		{SessionId: "child-working", TurnId: "child-turn", Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}},
		{SessionId: "sess-1", TurnId: "turn-old", Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: "call-idle", Name: "subagent", Kind: "subagent"}}},
		{SessionId: "child-idle", Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{ParentSessionId: "sess-1", ParentToolCallId: "call-idle"}}},
		{SessionId: "child-idle", TurnId: "idle-turn", Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}},
		{SessionId: "child-idle", TurnId: "idle-turn", Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "completed"}}},
	}
	endpoint, requests, dials := stopTurnHost(t, timeline)
	s.Exec = probeHostExec{
		Executor: &aopexec.Executor{BaseURL: endpoint, Token: "token", Agent: "local"},
		endpoint: endpoint, token: "token", agent: "local",
	}
	probed := make(chan struct{})
	var once sync.Once
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		once.Do(func() { close(probed) })
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
	s.SetPaused(true)

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	select {
	case <-probed:
	case <-time.After(5 * time.Second):
		t.Fatal("the takeover probe never ran")
	}
	if err := s.CancelRun(run.ID); err != nil {
		t.Fatalf("operator cancel: %v", err)
	}
	// Both requests are sent before the run settles, so a settled row means
	// they are already on the wire.
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
	canceled, closed := requests()
	if !slices.Contains(canceled, "sess-1/turn-1") || !slices.Equal(closed, []string{"child-working"}) {
		t.Fatalf("host requests: canceled %v closed %v, want the turn and only the working subagent", canceled, closed)
	}
	if got := dials(); got != 1 {
		t.Fatalf("host dials = %d, want one connection for the cancel and the children sweep", got)
	}
}
