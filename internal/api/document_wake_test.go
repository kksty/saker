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

	"github.com/kksty/saker/internal/collab"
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

func TestOperatorGoalAndDocumentEditsScheduleTheCommander(t *testing.T) {
	s, _ := newBindingServer(t)
	obs := startWakeObserver(t, s)

	rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{
		"statement": "拿到初始立足点", "start": "已知 10.0.0.0/24",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create goal = %d %s", rec.Code, rec.Body.String())
	}
	var g model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if p := obs.round(t, "goal_changed", "goal"); !strings.Contains(p, "拿到初始立足点") {
		t.Fatal("the round did not carry the new goal")
	}

	retired := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/update", map[string]any{
		"statement": "改短的终点", "start": "已知 10.0.0.0/24", "revision": s.Store.GoalRevision(g.ID),
	})
	if retired.Code != http.StatusGone || !strings.Contains(retired.Body.String(), "goal_definition_retired") {
		t.Fatalf("legacy goal definition edit = %d %s, want 410 retired", retired.Code, retired.Body.String())
	}
	if task, ok := s.Store.Document("task"); !ok || !strings.Contains(task.Text, "拿到初始立足点") || task.Revision != 1 {
		t.Fatalf("creating the legacy goal did not sync the task document: %+v", task)
	}
	obs.quiet(t)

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
	obs := startWakeObserver(t, s)

	create := func(statement string) model.Goal {
		t.Helper()
		rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{"statement": statement})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create goal = %d %s", rec.Code, rec.Body.String())
		}
		var g model.Goal
		if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
			t.Fatal(err)
		}
		obs.round(t, "goal_changed", "goal")
		return g
	}

	first := create("第一个终点")
	rec := call(t, s, http.MethodPost, "/api/goals/"+first.ID+"/close", map[string]any{"reason": "操作员撤回"})
	if rec.Code != http.StatusOK {
		t.Fatalf("close goal = %d %s", rec.Code, rec.Body.String())
	}
	obs.quiet(t)

	e, err := s.Store.AddEvidence(model.Evidence{URI: "in_new/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	second := create("第二个终点")
	rec = call(t, s, http.MethodPost, "/api/goals/"+second.ID+"/met", map[string]any{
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

func TestRetiredCommanderSessionGoalWriteDoesNotScheduleTheOperatorWake(t *testing.T) {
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
	attentionBefore := len(s.Store.CommanderAttention().Reasons)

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
	if rec.Code != http.StatusGone {
		t.Fatalf("commander goal edit = %d %s, want retired", rec.Code, rec.Body.String())
	}
	if got := s.goalByID(g.ID).Statement; got != "旧终点" {
		t.Fatalf("goal statement = %q", got)
	}
	obs.quiet(t)
	if after := len(s.Store.CommanderAttention().Reasons); after != attentionBefore {
		t.Fatalf("retired goal edit added attention: %d → %d", attentionBefore, after)
	}
}

func TestGoalManifestEditSchedulesTheCommander(t *testing.T) {
	s, _ := newBindingServer(t)
	obs := startWakeObserver(t, s)

	rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{"statement": "覆盖清单目标"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create goal = %d %s", rec.Code, rec.Body.String())
	}
	var g model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	obs.round(t, "goal_changed", "goal")

	manifest := map[string]any{
		"mode": "all", "source": "goal-document@v1",
		"members": []map[string]any{
			{"key": "10.0.0.5|endpoint|/b"},
			{"key": "10.0.0.5|endpoint|/a"},
		},
	}
	edit := func(body map[string]any, wantRound bool) {
		t.Helper()
		rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/update", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("manifest edit = %d %s", rec.Code, rec.Body.String())
		}
		if wantRound {
			obs.round(t, "goal_changed", "goal")
			return
		}
		obs.quiet(t)
	}
	edit(map[string]any{
		"statement": "覆盖清单目标", "revision": s.Store.GoalRevision(g.ID),
		"coverage_manifest": manifest,
	}, true)

	edit(map[string]any{
		"statement": "覆盖清单目标", "revision": s.Store.GoalRevision(g.ID),
		"coverage_manifest": manifest,
	}, false)
}
