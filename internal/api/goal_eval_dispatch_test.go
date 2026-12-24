package api

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type capturedExec struct {
	mu  sync.Mutex
	req executor.Request
}

func (e *capturedExec) Name() string { return "captured" }

func (e *capturedExec) Run(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.req = req
	e.mu.Unlock()
	emit(executor.Event{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)})
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func TestEvaluatorCriteriaCarriesTheSameTaskDescriptionAsTheExecutorBrief(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.LocalNode = "local"
	ex := &capturedExec{}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{
		Title:       "枚举门户的未授权入口",
		Description: "只做只读枚举，记下每个入口的响应码",
		Eval:        "列出可复现的未授权入口，并附上响应原文",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)

	ex.mu.Lock()
	req := ex.req
	ex.mu.Unlock()
	if req.Goal != in.Title {
		t.Fatalf("evaluator goal = %q, want the intent title %q", req.Goal, in.Title)
	}
	for _, want := range []string{in.Eval, in.Description} {
		if !strings.Contains(req.Eval, want) {
			t.Fatalf("eval criterion does not carry %q: %q", want, req.Eval)
		}
	}
	for _, want := range []string{in.Title, in.Description} {
		if !strings.Contains(req.Prompt, want) {
			t.Fatalf("executor brief does not carry %q:\n%s", want, req.Prompt)
		}
	}
	if strings.TrimSpace(req.Prompt) == strings.TrimSpace(req.Goal) {
		t.Fatal("the executor brief was collapsed into the evaluator goal")
	}
}
