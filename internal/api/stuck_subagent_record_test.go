package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const stuckSubagentReport = "停止时没能结束子会话（意图 in_e2e）：停止请求已发给子会话但 2s 内没有收到会话结束：child-1（等待期内最后一条子会话事件 23:48:31）；这些子会话在 run 结算后仍在工作，其报告已没有读取方"

type stuckSubagentExec struct{}

func (stuckSubagentExec) Name() string { return "stuck-subagent-harness" }

func (stuckSubagentExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	emit(executor.Event{Kind: executor.KindError, At: time.Now(), Text: stuckSubagentReport, Warning: stuckSubagentReport})
	return executor.Result{ExitCode: 0, StopReason: "canceled", SessionActivity: executor.SessionActivityActive}, nil
}

func TestStuckSubagentCloseReachesTheSettledRun(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.Exec = stuckSubagentExec{}

	in, err := p.Store.CreateIntent(model.Intent{Title: "停放时子会话未闭合"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run disappeared")
	}

	joined := strings.Join(run.Warnings, "\n")
	for _, want := range []string{"停止时没能结束子会话", "child-1", "没有收到会话结束"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("run.Warnings does not name %q: %v", want, run.Warnings)
		}
	}
	if run.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("run session_activity = %q, want %q", run.SessionActivity, executor.SessionActivityActive)
	}

	events := call(t, s, http.MethodGet, "/api/runs/"+runID+"/events", nil)
	if events.Code != http.StatusOK || !strings.Contains(events.Body.String(), `"kind":"warning"`) || !strings.Contains(events.Body.String(), "child-1") {
		t.Fatalf("run events = %d %s", events.Code, events.Body.String())
	}
}
