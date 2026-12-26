package decider

import (
	"context"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestHeartbeatWorthwhileAfterProjectDocumentEdit(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { calls++; return RoundResult{}, nil }
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	if _, err := st.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
		t.Fatal(err)
	}
	stopped, err := st.CreateIntent(model.Intent{Title: "stopped work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(stopped.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorCommander, "指挥官停止"
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	if r.heartbeatWorthwhile() {
		t.Fatal("an undisturbed board bought a heartbeat")
	}

	for _, tc := range []struct {
		kind  string
		label string
	}{
		{store.DocumentTask, "任务文档"},
		{store.DocumentConstraints, "内置约束"},
	} {
		if _, err := st.SaveDocument(0, tc.kind, "revised "+tc.kind, "operator"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveDocument(1, tc.kind, "final "+tc.kind, "operator"); err != nil {
			t.Fatal(err)
		}
		a := st.CommanderAttention()
		want := 1
		if tc.kind == store.DocumentTask {
			want = 2
			if len(a.Reasons) != want || a.Reasons[1].Code != "goal_changed" {
				t.Fatalf("task edit missing synchronized goal change: %+v", a)
			}
		}
		if len(a.Reasons) != want || a.Reasons[0].Code != "document_changed" || !strings.Contains(a.Reasons[0].Detail, tc.label) {
			t.Fatalf("%s edit attention = %+v, want document_changed naming %s", tc.kind, a.Reasons, tc.label)
		}
		if a.Local != want {
			t.Fatalf("%s edit local events = %d, want only the superseded revisions", tc.kind, a.Local)
		}
		if !r.heartbeatWorthwhile() {
			t.Fatalf("%s edit: the heartbeat found nothing worth a round", tc.kind)
		}
		before := calls
		d := r.Run(context.Background(), "document", false)
		if calls-before != 1 || d == nil || len(d.Attention) != want || d.Attention[0].Code != "document_changed" {
			t.Fatalf("%s edit round: calls=%d decision=%+v", tc.kind, calls-before, d)
		}
	}

	if _, err := st.SaveDocument(2, store.DocumentTask, "final "+store.DocumentTask, "operator"); err != nil {
		t.Fatal(err)
	}
	if a := st.CommanderAttention(); len(a.Reasons) != 0 || a.Local != 0 {
		t.Fatalf("an unchanged save raised attention: %+v", a)
	}
}

func TestNoNewFactsDoesNotImposeAStrategyOrFeeBreaker(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { calls++; return RoundResult{}, nil }
	for range 12 {
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Fallback != "" || d.Error != "" {
			t.Fatalf("unexpected policy decision: %+v", d)
		}
	}
	if calls != 12 || r.stalled != 12 {
		t.Fatalf("calls=%d observation=%d", calls, r.stalled)
	}
}

func TestHeartbeatIgnoresTheRoundsOwnRunBookkeeping(t *testing.T) {
	st := newStore(t)
	in, err := st.CreateIntent(model.Intent{Title: "已停放的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "测定完成"
	}); err != nil {
		t.Fatal(err)
	}

	before := board.Build(st, 20)
	r := NewRunner(st, nil, "")
	r.stalled = 3
	contentDigest := board.ContentDigest(before)
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	wakeDigest := board.Digest(before)

	run, err := st.AddRun(model.Run{IntentID: in.ID, Purpose: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(x *model.Run) {
		x.Status = model.RunDone
		x.ExitReason = "completed"
	}); err != nil {
		t.Fatal(err)
	}
	after := board.Build(st, 20)
	if board.ContentDigest(after) != contentDigest {
		t.Fatalf("test setup: run bookkeeping changed the content digest")
	}
	if board.Digest(after) == wakeDigest {
		t.Fatalf("test setup: run bookkeeping did not change the wake digest")
	}
	if r.heartbeatWorthwhile() {
		t.Fatal("a heartbeat woke for its own run bookkeeping: an idle project keeps paying for commander rounds")
	}

	if _, err := st.AddFact(model.Fact{Title: "新的侦察结果", IntentID: in.ID}); err != nil {
		t.Fatal(err)
	}
	if !r.heartbeatWorthwhile() {
		t.Fatal("a new fact must wake the heartbeat")
	}
}

func TestHeartbeatIdleDetailNamesAnOpenGoalWithoutWork(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "没有需要处理") {
		t.Fatalf("empty project detail = %q", got)
	}
	if _, err := st.AddGoal(model.Goal{Statement: "拿到初始立足点"}); err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "等操作员下发") {
		t.Fatalf("open goal without work detail = %q", got)
	}
	live, err := st.CreateIntent(model.Intent{Title: "还在跑的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "没有需要处理") {
		t.Fatalf("pending direction detail = %q", got)
	}
	if _, err := st.UpdateIntent(live.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "测定完成"
	}); err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "等操作员下发") {
		t.Fatalf("settled-direction detail = %q", got)
	}
}
