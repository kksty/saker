package api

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
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Node = "local" }); err != nil {
		t.Fatal(err)
	}
	return s, st, in, run, filepath.Join(s.CaseRoot, in.ID)
}

func writeTrackedSession(t *testing.T, workDir, runID, session, turn string) {
	t.Helper()
	writeTrackedSessionAt(t, workDir, runID, session, turn, "")
}

func writeTrackedSessionAt(t *testing.T, workDir, runID, session, turn, cursor string) {
	t.Helper()
	if err := aopexec.BindSession(workDir, runID, session); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workDir, ".saker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := `{"url":"http://host.test","agent":"local","session":"` + session + `","turn":"` + turn + `","cursor":"` + cursor + `"}`
	if err := os.WriteFile(filepath.Join(dir, "aop-session.json"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
}

func shortenReattachPolling(t *testing.T, d time.Duration) {
	t.Helper()
	old := reattachPollInterval
	reattachPollInterval = d
	t.Cleanup(func() { reattachPollInterval = old })
}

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

func TestRecoverSettlesAFinishedTrackedRunFromTheHostTimeline(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")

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
	if runs := st.Runs(); len(runs) != 1 {
		t.Fatalf("runs = %d, want the single settled run", len(runs))
	}
	assertNoRunningRuns(t, st)
}

func TestRecoverDoesNotAdoptAnOldMarkerBeforeTheNewRunBoundASession(t *testing.T) {
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-old", "turn-old")
	if err := aopexec.BindSession(workDir, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{Events: 2, StopReason: "completed"}, true, "c-old", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, a new run whose binding has no session must not read the old marker", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status == model.RunDone {
		t.Fatalf("new run was settled done from the previous run's session: %+v", got)
	}
}

func TestRecoverDoesNotSettleAResumedRunFromThePreviousRunsTerminalTurn(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	previous, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(previous.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.SessionID, r.SessionURL, r.SessionAgent = "sess-1", "http://host.test", "local"
		r.SessionTurn, r.SessionCursor = "turn-old", "cursor-old"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.ContinuedFrom = previous.ID }); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(workDir, aopexec.SessionInfo{
		URL: "http://host.test", Agent: "local", Session: "sess-1", Turn: "turn-old", Cursor: "cursor-old",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSessionForStart(workDir, run.ID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{Events: 2, StopReason: "completed"}, true, "cursor-new", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, the resumed run must not settle from the previous run's terminal turn", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("resumed run = %s/%s, want canceled/restart", got.Status, got.CancelCause)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent after recovery = %s, want pending", settled.Status)
	}
}

func TestRecoverSettlesAFailedTrackedRunFromTheHostTimeline(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")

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

func TestRecoverSettlesAHostCanceledTrackedRunAsCanceled(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")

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

func TestRecoverLeavesUnfinishedTrackedRunToTheCrashSweep(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")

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

func TestRecoverKeepsRunningWhenTheProbeFails(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")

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

func TestRecoverDoesNotSettleOverAStopThatLandedWhileRunning(t *testing.T) {
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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

func TestRecoverDoesNotProbePreviousRunsTurnForAContinuedRun(t *testing.T) {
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
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.ContinuedFrom = previous.ID }); err != nil {
		t.Fatal(err)
	}
	probes := 0
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		probes++
		return executor.Result{StopReason: "completed"}, true, "c10", nil
	}

	if _, err := s.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if probes != 0 {
		t.Fatalf("probes = %d, the continued run must not adopt the previous run's terminal turn", probes)
	}
	got, _ := st.GetRun(run.ID)
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want the crash sweep's canceled/restart", got.Status, got.CancelCause)
	}
	assertNoRunningRuns(t, st)
}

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

func TestRecoverAdoptsARunningTurnAndSettlesItsTerminal(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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

func TestAdoptedRunSettlesCanceledWhenTheOperatorStopsIt(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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
	got, _ := st.GetRun(run.ID)
	if got.CancelCause != model.CancelCauseOperator {
		t.Fatalf("cancel cause = %q, want operator", got.CancelCause)
	}
	if !strings.Contains(got.ExitReason, "已取消") {
		t.Fatalf("exit reason = %q, want the operator cancel reason", got.ExitReason)
	}
	settled, _ := st.GetIntent(in.ID)
	if settled.Status != model.StatusParked {
		t.Fatalf("intent status = %s, want parked for an operator stop", settled.Status)
	}
}

func TestRecoveringAgainLeavesAnAdoptedRunAlone(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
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
	if err := s.CancelRun(run.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetRun(run.ID)
		return ok && got.Status == model.RunCanceled
	})
}

func TestAdoptedRunSettlesCanceledOnProjectPause(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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

func TestAdoptedRunGivesUpAfterRepeatedProbeFailures(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
	var calls atomic.Int32
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		if calls.Add(1) == 1 {
			return executor.Result{Events: 1}, false, "c1", nil
		}
		return executor.Result{}, false, "", errors.New("timeline unavailable")
	}
	cleanUpAdopted(t, s)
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

func TestAdoptedRunSettlesCanceledWhenTheTurnTimeoutExpires(t *testing.T) {
	shortenReattachPolling(t, 5*time.Millisecond)
	s, st, in, run, workDir := trackedRunFixture(t)
	s.Timeout = 40 * time.Millisecond
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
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

func TestAdoptedRunIsStoppedByTheIdleWatchdog(t *testing.T) {
	shortenReattachPolling(t, time.Hour)
	s, st, in, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
	s.ReplayTrackedSession = func(context.Context, aopexec.SessionInfo) (executor.Result, bool, string, error) {
		return executor.Result{Events: 1}, false, "c1", nil
	}
	cleanUpAdopted(t, s)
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
			writeTrackedSession(t, workDir, run.ID, "sess-1", tc.turn)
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

func TestRecoverRereadsFromTheStartWhenTheCursorIsPastTheTerminal(t *testing.T) {
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSessionAt(t, workDir, run.ID, "sess-1", "turn-1", "c9")
	var calls atomic.Int32
	s.ReplayTrackedSession = func(_ context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
		calls.Add(1)
		if loc.Cursor != "" {
			return executor.Result{}, false, loc.Cursor, nil
		}
		return executor.Result{Events: 2, StopReason: "completed"}, true, "c10", nil
	}
	cleanUpAdopted(t, s)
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

func TestAdoptedRunCancelsTheHostTurnWhenStopped(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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

func TestAdoptedRunStopEndsTheSubagentsTheSessionStillRuns(t *testing.T) {
	shortenReattachPolling(t, 10*time.Millisecond)
	s, st, _, run, workDir := trackedRunFixture(t)
	writeTrackedSession(t, workDir, run.ID, "sess-1", "turn-1")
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
