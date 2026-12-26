package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestCanceledRunRetryUsesNextGenerationAndDispatchCount(t *testing.T) {
	s, ex, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCauseOperator, "人工取消"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked
	})
	runID, err := s.RetryIntent(in.ID, "", false)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	cur, _ := s.Store.GetRun(runID)
	if cur.Generation != 2 {
		t.Fatalf("retry generation = %d, want 2", cur.Generation)
	}
	if prompt := ex.requests()[1].Prompt; !strings.Contains(prompt, "第 2 次派发") {
		t.Fatalf("retry prompt does not count both dispatches:\n%s", prompt)
	}
}

func TestPausedRunResumeUsesNextGenerationAndDispatchCount(t *testing.T) {
	s, ex, in := newSteerServer(t)
	s.SetPaused(true)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRunWithCause(live.RunID, model.CancelCausePause, "项目暂停"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusPending
	})
	s.SetPaused(false)
	s.pump()
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	cur, _ := s.Store.GetIntent(in.ID)
	run, _ := s.Store.GetRun(cur.RunID)
	if run.Generation != 2 {
		t.Fatalf("resumed generation = %d, want 2", run.Generation)
	}
	if prompt := ex.requests()[1].Prompt; !strings.Contains(prompt, "第 2 次派发") {
		t.Fatalf("resume prompt does not count the paused dispatch:\n%s", prompt)
	}
}
