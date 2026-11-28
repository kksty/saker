package api

import (
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestRunObservationPreservesSessionAndCountsOnlyStructuredToolFailures(t *testing.T) {
	s, p := newBindingServer(t)
	run, err := p.Store.AddRun(model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)
	defer s.closeJournal(run.ID)
	for _, ev := range []executor.Event{
		{Kind: executor.KindSession, SessionID: "native-session"},
		{Kind: executor.KindMessage, Text: "failed error failed"},
		{Kind: executor.KindToolResult, OK: executor.BoolPtr(true), Text: "expected error response"},
		{Kind: executor.KindToolResult, OK: executor.BoolPtr(false), Text: ""},
	} {
		if err := s.appendRunEvent(run.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	_, err = p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone })
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(p.Store.Path())
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reopened.GetRun(run.ID)
	if got.SessionID != "native-session" || got.ToolFailures != 1 {
		t.Fatalf("bad observation: %+v", got)
	}
}

// A subagent event is journaled under the run but is not the run's own session
// or turn. It must not replace SessionID, count a child tool failure as the
// parent's, or make a child turn_ended look like the run's terminal.
func TestRunObservationKeepsChildEventsOutOfRootState(t *testing.T) {
	s, p := newBindingServer(t)
	run, err := p.Store.AddRun(model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)
	defer s.closeJournal(run.ID)
	parent := "native-session"
	for _, ev := range []executor.Event{
		{Kind: executor.KindSession, SessionID: parent},
		{Kind: executor.KindMessage, SessionID: parent, Role: "assistant", Text: "parent asked for a subagent"},
		{
			Kind: executor.KindSession, SessionID: "child", ParentSessionID: parent,
			ParentToolCallID: "call-1", RunMode: "background", ContextMode: "fork",
		},
		{Kind: executor.KindToolResult, SessionID: "child", ParentSessionID: parent, OK: executor.BoolPtr(false)},
		{Kind: executor.KindUsage, SessionID: "child", ParentSessionID: parent, Tokens: 99, ContextTokens: 90000},
		{Kind: executor.KindTurnEnd, SessionID: "child", ParentSessionID: parent, TurnID: "child-turn", StopReason: "completed"},
	} {
		if err := s.appendRunEvent(run.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := p.Store.GetRun(run.ID)
	if got.SessionID != parent {
		t.Fatalf("run session = %q, child event replaced it", got.SessionID)
	}
	if got.ToolFailures != 0 {
		t.Fatalf("child tool failure counted on the run: %d", got.ToolFailures)
	}
	if got.ContextTokens != 0 {
		t.Fatalf("child context pressure counted on the run: %d", got.ContextTokens)
	}
	if got.HarnessTurnEnded {
		t.Fatal("child turn_ended made the run look finished")
	}
}
