package api

import (
	"testing"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func TestAutoResumeRefusalDoesNotSpendTheBudget(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "传输失败", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.StoppedReason = "运行失败：传输" }); err != nil {
		t.Fatal(err)
	}
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })

	s.MaxWorkers = 1
	s.GlobalRunning = func() int { return 1 }
	s.autoResumeFire("run_transport", in.ID, nil)
	if used := autoResumeUsed(in.ID); used != 0 {
		t.Fatalf("a refused start spent %d of the resume budget, want 0", used)
	}
	if got, _ := p.Store.GetIntent(in.ID); got.Status != model.StatusPending {
		t.Fatalf("a refused attempt changed the direction to %q", got.Status)
	}

	s.GlobalRunning = func() int { return 0 }
	s.autoResumeFire("run_transport", in.ID, nil)
	if used := autoResumeUsed(in.ID); used != 1 {
		t.Fatalf("a started resume charged %d, want 1", used)
	}
	got, _ := p.Store.GetIntent(in.ID)
	if got.RunID == "" {
		t.Fatalf("the started resume left no run on the direction (status %q)", got.Status)
	}
	waitRun(t, p, got.RunID)
}

func TestAutoResumeBudgetExhaustionLeavesPendingWithTheFailure(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "三次传输失败", Description: "d"})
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
	for i := 0; i < maxAutoResumes; i++ {
		autoResumeMark(in.ID)
	}

	s.autoResumeAfterFailure(run.ID, in.ID, model.RunFailed, executor.Result{FailureClass: aop.FailureTransport})
	got, _ := p.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != "" || got.StoppedReason == "" {
		t.Fatalf("budget exhaustion settled = %+v, want pending with the failure and no stop actor", got)
	}
}
