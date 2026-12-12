package decider

import (
	"context"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A start point or built-in constraint the operator just rewrote is global
// demand. SaveDocument always wrote a history row, but attention routed kind
// "document" to the local bucket, so with nothing running the heartbeat found
// nothing worth a round and a non-forced wake was admitted for zero rounds: the
// commander never saw the new words until some other event woke it. The row now
// carries document_changed, exactly one reason for the newest revision.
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
		{store.DocumentScope, "起点"},
		{store.DocumentConstraints, "内置约束"},
	} {
		if _, err := st.SaveDocument(0, tc.kind, "revised "+tc.kind, "operator"); err != nil {
			t.Fatal(err)
		}
		// A second save before the round supersedes the first: only the newest
		// revision is demand, so the round still carries one reason per document.
		if _, err := st.SaveDocument(1, tc.kind, "final "+tc.kind, "operator"); err != nil {
			t.Fatal(err)
		}
		a := st.CommanderAttention()
		if len(a.Reasons) != 1 || a.Reasons[0].Code != "document_changed" || !strings.Contains(a.Reasons[0].Detail, tc.label) {
			t.Fatalf("%s edit attention = %+v, want one document_changed naming %s", tc.kind, a.Reasons, tc.label)
		}
		if a.Local != 1 {
			t.Fatalf("%s edit local events = %d, want the superseded revision only", tc.kind, a.Local)
		}
		if !r.heartbeatWorthwhile() {
			t.Fatalf("%s edit: the heartbeat found nothing worth a round", tc.kind)
		}
		// The wake an operator edit schedules is not forced; the journal reason
		// is what admits it.
		before := calls
		d := r.Run(context.Background(), "document", false)
		if calls-before != 1 || d == nil || len(d.Attention) != 1 || d.Attention[0].Code != "document_changed" {
			t.Fatalf("%s edit round: calls=%d decision=%+v", tc.kind, calls-before, d)
		}
	}

	// A save whose text did not change writes no revision and is not demand.
	if _, err := st.SaveDocument(2, store.DocumentScope, "final "+store.DocumentScope, "operator"); err != nil {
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

// Durable event routing ignores commander bookkeeping, and a fact recorded on a
// parked direction is a local record: it no longer buys a heartbeat round. Queued
// work with nobody running is the remaining global demand, so that is what the
// test uses as the wake.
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
	// This fixture models a previous successful global delivery. The durable
	// attention cursor, rather than a process-local digest, owns that receipt.
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	wakeDigest := board.Digest(before)

	// The round the heartbeat itself runs: one commander run row, then its
	// settle. This is bookkeeping, not content.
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

	// A fact on the parked direction is local: no round.
	if _, err := st.AddFact(model.Fact{Title: "新的侦察结果", IntentID: in.ID}); err != nil {
		t.Fatal(err)
	}
	if r.heartbeatWorthwhile() {
		t.Fatal("a fact on a parked direction woke the heartbeat")
	}
	// Queued work with nobody running is the global demand.
	if _, err := st.CreateIntent(model.Intent{Title: "无人承接的下一步"}); err != nil {
		t.Fatal(err)
	}
	if !r.heartbeatWorthwhile() {
		t.Fatal("queued work with nobody running must wake the heartbeat")
	}
}

// An open goal with no pending or running direction is the state the operator
// has to resolve. The idle card must name that decision instead of claiming
// nothing changed; otherwise "not done, not paused, not running" looks dead.
func TestHeartbeatIdleDetailNamesAnOpenGoalWithoutWork(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "没有需要处理") {
		t.Fatalf("empty project detail = %q", got)
	}
	if _, err := st.AddGoal(model.Goal{Statement: "拿到初始立足点"}); err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "等指挥官或操作员决定下一步") {
		t.Fatalf("open goal without work detail = %q", got)
	}
	live, err := st.CreateIntent(model.Intent{Title: "还在跑的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "没有需要处理") {
		t.Fatalf("pending direction detail = %q", got)
	}
	// A parked direction is settled, not work in flight. Counting it as live
	// made the card claim "没有需要处理的变化" while the goal was open and nothing
	// could move: the operator never saw the decision they had to make.
	if _, err := st.UpdateIntent(live.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "测定完成"
	}); err != nil {
		t.Fatal(err)
	}
	if got := r.heartbeatIdleDetail(); !strings.Contains(got, "等指挥官或操作员决定下一步") {
		t.Fatalf("settled-direction detail = %q", got)
	}
}
