package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/brake"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func failedTransportDirection(t *testing.T, p *project.Project, title string) (intentID, runID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(p.Dir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.RunID = run.ID
		i.StoppedReason = "运行失败：传输"
	}); err != nil {
		t.Fatal(err)
	}
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })
	return in.ID, run.ID
}

func TestSharedDependencyGateStopsTheSecondRecovery(t *testing.T) {
	s, p := newBindingServer(t)
	previousBrake := autoResumeBrake
	autoResumeBrake = brake.New(brake.Options{Cooldown: time.Hour, Window: time.Hour, Max: 1})
	t.Cleanup(func() { autoResumeBrake = previousBrake })
	previousDelays := autoResumeDelays
	autoResumeDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { autoResumeDelays = previousDelays })

	res := executor.Result{FailureClass: aop.FailureTransport}
	firstIntent, firstRun := failedTransportDirection(t, p, "第一条传输失败的方向")
	secondIntent, secondRun := failedTransportDirection(t, p, "第二条传输失败的方向")

	s.autoResumeAfterFailure(firstRun, firstIntent, model.RunFailed, res)
	if autoResumeUsed(firstIntent) != 0 {
		t.Fatal("the budget is charged when the retry starts, not when the timer is armed")
	}
	if skipped := autoresumeSkip(t, s, firstRun); skipped != "" {
		t.Fatalf("the first direction was skipped: %q", skipped)
	}

	s.autoResumeAfterFailure(secondRun, secondIntent, model.RunFailed, res)
	if used := autoResumeUsed(secondIntent); used != 0 {
		t.Fatalf("a refused recovery spent %d of the second direction's budget", used)
	}
	skipped := autoresumeSkip(t, s, secondRun)
	if !strings.Contains(skipped, "共享依赖闸") {
		t.Fatalf("second direction skip note = %q, want the shared-dependency refusal", skipped)
	}
	if got, _ := p.Store.GetIntent(secondIntent); got.Status != model.StatusPending {
		t.Fatalf("a refused recovery changed the direction to %q", got.Status)
	}
}

func TestCompletedRunClearsTheSharedDependencyGate(t *testing.T) {
	s, p := newBindingServer(t)
	previousBrake := autoResumeBrake
	autoResumeBrake = brake.New(brake.Options{Cooldown: time.Hour, Window: time.Hour, Max: 1})
	t.Cleanup(func() { autoResumeBrake = previousBrake })
	previousDelays := autoResumeDelays
	autoResumeDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { autoResumeDelays = previousDelays })

	res := executor.Result{FailureClass: aop.FailureTransport}
	firstIntent, firstRun := failedTransportDirection(t, p, "先占住闸门")
	s.autoResumeAfterFailure(firstRun, firstIntent, model.RunFailed, res)

	key := s.recoveryKey(firstRun)
	if slot, _ := autoResumeBrake.Reserve(key); slot != nil {
		t.Fatal("fixture did not fill the gate")
	}
	doneIntent, doneRun := failedTransportDirection(t, p, "同一依赖上的完成")
	s.finish(doneRun, doneIntent, model.RunDone, "", executor.Result{}, 0)
	if slot, reason := autoResumeBrake.Reserve(key); slot == nil {
		t.Fatalf("gate was not cleared after a completed run: %s", reason)
	}
}

func autoresumeSkip(t *testing.T, s *Server, runID string) string {
	t.Helper()
	for _, line := range readJournalFileLines(t, s.DataDir, runID) {
		if line["kind"] != "run_autoresume" {
			continue
		}
		if skipped, ok := line["skipped"].(string); ok {
			return skipped
		}
	}
	return ""
}
