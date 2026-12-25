package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
)

type appendGoalCommander struct {
	mu    sync.Mutex
	calls int
}

func (c *appendGoalCommander) run(context.Context, string, bool) (decider.RoundResult, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return decider.RoundResult{}, nil
}

func (c *appendGoalCommander) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func startAppendGoalDecider(t *testing.T, st *store.Store) (*decider.Runner, *appendGoalCommander) {
	t.Helper()
	cmd := &appendGoalCommander{}
	r := decider.NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = cmd.run
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.Start(ctx)
	return r, cmd
}

func seedStampedGoal(t *testing.T, st *store.Store) model.Goal {
	t.Helper()
	e, err := st.AddEvidence(model.Evidence{URI: "in_old/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "旧目标依据", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "旧目标：拿到一条可复核证据"})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := st.PinGoal(g.ID, e.ID, "旧目标的盖章理由", []string{f.ID})
	if err != nil {
		t.Fatal(err)
	}
	return pinned
}

func TestTaskDocumentEditResumesCompletionStandbyWithANewGoal(t *testing.T) {
	s, p := newBindingServer(t)
	dec, _ := startAppendGoalDecider(t, s.Store)
	s.Decider = dec
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	if !s.paused.Load() || !dec.Paused() {
		t.Fatal("fixture is not in completion standby")
	}

	rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "下一阶段：验证 10.0.0.8 的只读入口", "revision": 0,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("task edit after completion = %d: %s", rec.Code, rec.Body.String())
	}
	state := s.projectState()
	if state.Paused || state.Kind != pauseKindRunning || p.IsPaused() || dec.Paused() {
		t.Fatalf("new task left the project in completion standby: state=%+v paused=%v deciderPaused=%v", state, p.IsPaused(), dec.Paused())
	}
	goal, _, ok := s.Store.CurrentGoal()
	if !ok || goal.Statement != "下一阶段：验证 10.0.0.8 的只读入口" {
		t.Fatalf("new task did not create an open goal: %+v ok=%v", goal, ok)
	}
	if task, ok := s.Store.Document("task"); !ok || task.Text != goal.Statement {
		t.Fatalf("task document and open goal disagree: %+v", task)
	}
}

func TestTaskDocumentEditDoesNotClearAManualPause(t *testing.T) {
	s, _ := newBindingServer(t)
	dec, _ := startAppendGoalDecider(t, s.Store)
	s.Decider = dec
	seedStampedGoal(t, s.Store)
	s.RestorePauseKind(project.PauseKindManualPause)
	s.SetPaused(true)
	dec.PauseFor("操作员人工暂停")
	if got := s.projectState().Kind; got != pauseKindManualPause {
		t.Fatalf("fixture kind = %q, want manual", got)
	}

	rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "下一阶段：验证 10.0.0.8 的只读入口", "revision": 0,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("task edit during manual pause = %d: %s", rec.Code, rec.Body.String())
	}
	state := s.projectState()
	if !state.Paused || state.Kind != pauseKindManualPause || !dec.Paused() {
		t.Fatalf("manual pause was cleared by task editing: state=%+v deciderPaused=%v", state, dec.Paused())
	}
	if _, _, ok := s.Store.CurrentGoal(); !ok {
		t.Fatal("new open goal was not created")
	}
}
