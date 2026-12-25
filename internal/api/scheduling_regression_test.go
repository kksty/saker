package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func TestAutoResumeDoesNotReplayUnknownExternalAction(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "unknown side effect"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Store.BeginAction(in.ID, run.ID, "restart", "restart service", "job:1"); err != nil {
		t.Fatal(err)
	}
	oldDelays := autoResumeDelays
	autoResumeDelays = []time.Duration{20 * time.Millisecond}
	t.Cleanup(func() { autoResumeDelays = oldDelays })
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })

	s.finish(run.ID, in.ID, model.RunFailed, "connection reset by peer",
		executor.Result{FailureClass: aop.FailureTransport}, 0)
	actions := p.Store.Actions(in.ID)
	if len(actions) != 1 || actions[0].State != model.ActionUnknown {
		t.Fatalf("fixture external action = %+v, want unknown", actions)
	}
	time.Sleep(80 * time.Millisecond)
	if runs := len(p.Store.Runs()); runs != 1 {
		t.Fatalf("auto-resume started %d runs after an unknown action, want 1 total", runs)
	}
	if used := autoResumeUsed(in.ID); used != 0 {
		t.Fatalf("auto-resume charged %d attempts despite the unknown action", used)
	}
}

func TestAutoResumeTimerOnlyRetriesItsOwnRun(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "old timer"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusPending
		i.StoppedReason = "运行失败：传输"
	}); err != nil {
		t.Fatal(err)
	}
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })
	before := len(p.Store.Runs())
	s.autoResumeFire("run_old", in.ID, nil)
	if got := len(p.Store.Runs()); got != before {
		t.Fatalf("an old auto-resume timer started a run: %d -> %d", before, got)
	}
	if used := autoResumeUsed(in.ID); used != 0 {
		t.Fatalf("an old auto-resume timer spent %d attempts", used)
	}
	if got, _ := p.Store.GetIntent(in.ID); got.RunID != run.ID {
		t.Fatalf("timer changed the current run binding to %q, want %q", got.RunID, run.ID)
	}
}

func TestTransportFailureWithAutoResumeDoesNotWakeCommanderImmediately(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "transient transport failure"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	oldDelays := autoResumeDelays
	autoResumeDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { autoResumeDelays = oldDelays })
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })
	key := s.recoveryKey(run.ID)
	autoResumeBrake.Reset(key)
	t.Cleanup(func() { autoResumeBrake.Reset(key); s.clearAutoResumePending(run.ID) })

	r := decider.NewRunner(p.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.Session = func() decider.RoundContext { return decider.RoundContext{Resume: true} }
	rounds := make(chan string, 4)
	r.Commander = func(_ context.Context, _ string, _ bool) (decider.RoundResult, error) {
		rounds <- r.Status().Activity.Wake
		return decider.RoundResult{}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Wait() })
	r.Start(ctx)
	s.Decider = r

	s.finish(run.ID, in.ID, model.RunFailed, "connection reset by peer",
		executor.Result{FailureClass: aop.FailureTransport}, 0)
	select {
	case wake := <-rounds:
		t.Fatalf("transport failure with a scheduled auto-resume still bought a %s round", wake)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestStartWakeFailureEscalatesOnceToTheCommander(t *testing.T) {
	s, p := newBindingServer(t)
	s.MaxRuns = 0
	s.MaxWorkers = 1
	s.GlobalRunning = func() int { return 1 }
	in, err := p.Store.CreateIntent(model.Intent{Title: "ready wait without capacity"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusWaiting
		i.Wait = &model.Wait{Actions: []string{"ax_fixture"}}
	}); err != nil {
		t.Fatal(err)
	}
	ready, _ := p.Store.GetIntent(in.ID)
	r := decider.NewRunner(p.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.Session = func() decider.RoundContext { return decider.RoundContext{Resume: true} }
	rounds := make(chan string, 4)
	r.Commander = func(_ context.Context, _ string, _ bool) (decider.RoundResult, error) {
		rounds <- r.Status().Activity.Wake
		return decider.RoundResult{}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Wait() })
	r.Start(ctx)
	s.Decider = r

	s.startWake(ready)
	select {
	case wake := <-rounds:
		if wake != "dispatch_failed" {
			t.Fatalf("dispatch failure wake = %q, want dispatch_failed", wake)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startWake failure did not wake the commander")
	}
	s.startWake(ready)
	select {
	case wake := <-rounds:
		t.Fatalf("the same persistent dispatch failure bought another %s round", wake)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestRetiredCommanderGoalEditDoesNotWakeOnWatch(t *testing.T) {
	s, _ := newBindingServer(t)
	run, err := s.Store.AddRun(model.Run{Purpose: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	s.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != "evt-op-goal" {
			return NativeMessage{}, false
		}
		return NativeMessage{IOAMessageID: "ioa-op-goal", EventID: "evt-op-goal",
			From: collab.OperatorID, To: collab.CommanderID, Text: "把终点改短"}, true
	}
	g, err := s.Store.AddGoal(model.Goal{Statement: "旧终点", UpdatedBy: collab.OperatorID})
	if err != nil {
		t.Fatal(err)
	}
	obs := startWakeObserver(t, s)

	body, _ := json.Marshal(map[string]any{
		"statement": "新终点", "operator_message_id": "evt-op-goal", "revision": s.Store.GoalRevision(g.ID),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/goals/"+g.ID+"/update", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithIdentity(req.Context(), collab.Identity{ParticipantID: collab.CommanderID, RunID: run.ID}))
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("commander goal edit = %d %s, want route removed", rec.Code, rec.Body.String())
	}
	obs.quiet(t)
}

func TestBoardAndPromptReportInstanceCapacity(t *testing.T) {
	s, _ := newBindingServer(t)
	s.MaxRuns = 3
	s.MaxWorkers = 2
	s.GlobalRunning = func() int { return 2 }
	rec := call(t, s, http.MethodGet, "/api/board", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"instance_limit":2`) ||
		!strings.Contains(rec.Body.String(), `"instance_running":2`) ||
		!strings.Contains(rec.Body.String(), `"instance_free":0`) {
		t.Fatalf("board lacks instance capacity: %s", rec.Body.String())
	}
	if h := s.Lifecycle.HasCapacity(); h {
		t.Fatal("project capacity says yes while the instance limit is full")
	}
}

func TestStaleAutoResumeTimerDoesNotSwallowNewerRunFailure(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "retry twice"})
	if err != nil {
		t.Fatal(err)
	}
	_, run1, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	oldDelays := autoResumeDelays
	autoResumeDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { autoResumeDelays = oldDelays })
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })
	var run2ID string
	t.Cleanup(func() {
		s.clearAutoResumePending(run1.ID)
		if run2ID != "" {
			s.clearAutoResumePending(run2ID)
		}
	})

	s.finish(run1.ID, in.ID, model.RunFailed, "connection reset by peer", executor.Result{FailureClass: aop.FailureTransport}, 0)
	if !s.autoResumePendingForRun(in.ID, run1.ID) {
		t.Fatal("first transport failure did not schedule auto-resume")
	}
	run2ID, err = s.startRunWithDispatcher(in.ID, "", "", false, false, "")
	if err != nil {
		t.Fatalf("manual restart after failure: %v", err)
	}
	s.finish(run2ID, in.ID, model.RunFailed, "connection reset by peer", executor.Result{FailureClass: aop.FailureTransport}, 0)
	if !s.autoResumePendingForRun(in.ID, run2ID) {
		t.Fatal("the new run failure was swallowed by the old auto-resume timer")
	}
	// The old timer must only discard its own pending entry.
	s.autoResumeFire(run1.ID, in.ID, nil)
	if s.autoResumePendingForRun(in.ID, run1.ID) {
		t.Fatal("stale timer kept its old pending entry")
	}
	if !s.autoResumePendingForRun(in.ID, run2ID) {
		t.Fatal("stale timer cleared the newer run's pending auto-resume")
	}
}

func TestOperatorParkAndReopenClearTheDispatchWakeDedup(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "dispatch wake cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	seed := func() {
		s.dispatchWakeMu.Lock()
		s.dispatchWake = map[string]string{in.ID: "same detail"}
		s.dispatchWakeMu.Unlock()
	}
	pending := func() bool {
		s.dispatchWakeMu.Lock()
		defer s.dispatchWakeMu.Unlock()
		return s.dispatchWake[in.ID] != ""
	}
	seed()
	if _, err := s.ParkIntentBy(in.ID, "operator stops it", model.StopActorOperator); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Fatal("a direct park left the old dispatch-failure dedup entry behind")
	}
	seed()
	if _, err := s.ReopenIntent(in.ID); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Fatal("reopening a parked intent left the old dispatch-failure dedup entry behind")
	}
}
