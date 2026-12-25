package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
)

type observedRound struct {
	prompt string
	wake   string
}

type wakeObserver struct {
	rounds  chan observedRound
	settled chan struct{}
}

func startWakeObserver(t *testing.T, s *Server) *wakeObserver {
	t.Helper()
	obs := &wakeObserver{rounds: make(chan observedRound, 8), settled: make(chan struct{}, 8)}
	var r *decider.Runner
	r = decider.NewRunner(s.Store, nil, "")
	r.ModelName = "fixture"
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	r.Commander = func(_ context.Context, prompt string, _ bool) (decider.RoundResult, error) {
		obs.rounds <- observedRound{prompt: prompt, wake: r.Status().Activity.Wake}
		return decider.RoundResult{}, nil
	}
	r.Settled = func() { obs.settled <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.Start(ctx)
	s.Decider = r
	return obs
}

func (o *wakeObserver) round(t *testing.T, code, wake string) string {
	t.Helper()
	select {
	case got := <-o.rounds:
		if !strings.Contains(got.prompt, `"code":"`+code+`"`) {
			t.Fatalf("round prompt carries no %s reason: %.300s", code, got.prompt)
		}
		if got.wake != wake {
			t.Fatalf("round wake = %q, want %q", got.wake, wake)
		}
		return got.prompt
	case <-o.settled:
		t.Fatalf("the project settled instead of running the %s round", code)
	case <-time.After(5 * time.Second):
		t.Fatalf("no round carried %s", code)
	}
	return ""
}

func (o *wakeObserver) quiet(t *testing.T) {
	t.Helper()
	select {
	case got := <-o.rounds:
		t.Fatalf("a write bought a round it should not have: %.300s", got.prompt)
	case <-o.settled:
		t.Fatal("the project settled on a write that changed nothing")
	case <-time.After(150 * time.Millisecond):
	}
}

func (o *wakeObserver) settle(t *testing.T) {
	t.Helper()
	select {
	case got := <-o.rounds:
		t.Fatalf("a finished engagement bought a model round: %.300s", got.prompt)
	case <-o.settled:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the last open goal did not settle the project")
	}
}

func TestOperatorTaskAndConstraintEditsScheduleTheCommander(t *testing.T) {
	s, _ := newBindingServer(t)
	if _, err := s.Store.AddGoal(model.Goal{Statement: "拿到初始立足点"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SaveTaskDocument(0, "拿到初始立足点", "operator"); err != nil {
		t.Fatal(err)
	}
	obs := startWakeObserver(t, s)

	save := func(path, text string, revision uint64, wantQuiet bool) {
		t.Helper()
		rec := call(t, s, http.MethodPut, path, map[string]any{"text": text, "revision": revision})
		if rec.Code != http.StatusOK {
			t.Fatalf("save %s = %d %s", path, rec.Code, rec.Body.String())
		}
		if wantQuiet {
			obs.quiet(t)
		}
	}

	save("/api/documents/task", "任务：已拿到 10.0.0.5 的 shell 并验证可执行命令", 1, false)
	obs.round(t, "document_changed", "document")
	save("/api/documents/task", "任务：已拿到 10.0.0.5 的 shell 并验证可执行命令", 2, true)
	save("/api/documents/constraints", "内置约束：只读验证，不写数据", 0, false)
	obs.round(t, "document_changed", "document")
}

func TestClosingOrStampingTheLastGoalCostsNoModelRound(t *testing.T) {
	s, _ := newBindingServer(t)
	first, err := s.Store.AddGoal(model.Goal{Statement: "第一个终点"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.CloseGoal(first.ID, "操作员撤回", "", ""); err != nil {
		t.Fatal(err)
	}
	second, err := s.Store.AddGoal(model.Goal{Statement: "第二个终点"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SaveTaskDocument(0, "第二个终点", "operator"); err != nil {
		t.Fatal(err)
	}
	obs := startWakeObserver(t, s)

	e, err := s.Store.AddEvidence(model.Evidence{URI: "in_new/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/goals/"+second.ID+"/met", map[string]any{
		"evidence_id": e.ID, "note": "证据文件已归档",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stamp goal = %d %s", rec.Code, rec.Body.String())
	}
	obs.settle(t)

	rec = call(t, s, http.MethodPost, "/api/goals/"+second.ID+"/reopen", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen goal = %d %s", rec.Code, rec.Body.String())
	}
	obs.round(t, "goal_changed", "goal")
}

func TestLegacyGoalDefinitionWriteRoutesDoNotWake(t *testing.T) {
	s, _ := newBindingServer(t)
	if _, err := s.Store.AddGoal(model.Goal{Statement: "旧终点"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SaveTaskDocument(0, "旧终点", "operator"); err != nil {
		t.Fatal(err)
	}
	obs := startWakeObserver(t, s)
	for _, path := range []string{"/api/goals", "/api/goals/g_missing/update", "/api/project/append-goal"} {
		rec := call(t, s, http.MethodPost, path, map[string]any{"statement": "新终点"})
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s = %d %s, want retired route", path, rec.Code, rec.Body.String())
		}
	}
	obs.quiet(t)
}
