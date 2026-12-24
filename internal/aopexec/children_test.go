package aopexec

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/executor"
)

func runFakeChild(t *testing.T, child *fakeChild) (executor.Result, []executor.Event) {
	return runFakeChildHost(t, &fakeHost{child: child})
}

func runFakeChildHost(t *testing.T, h *fakeHost) (executor.Result, []executor.Event) {
	t.Helper()
	work := t.TempDir()
	h.sessions = map[string]bool{}
	h.hostDir = filepath.Dir(work)
	ex, done := newFake(t, h)
	defer done()
	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "find the token", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("run with child: %v", err)
	}
	return res, events
}

func TestRunAttributesChildSessionAndItsUsage(t *testing.T) {
	res, events := runFakeChild(t, &fakeChild{tokens: 11})

	if res.Tokens != 5726 {
		t.Fatalf("run tokens = %d, want parent 5715 + child 11", res.Tokens)
	}
	if res.ChildUsage.Tokens != 11 || !res.ChildUsage.UsageKnown {
		t.Fatalf("child usage = %+v", res.ChildUsage)
	}
	if len(res.Children) != 1 {
		t.Fatalf("children = %+v, want one", res.Children)
	}
	child := res.Children[0]
	if child.SessionID != "child-1" || child.ParentToolCallID != "call-child" || !child.Ended {
		t.Fatalf("child observation = %+v", child)
	}
	if child.RunMode != "background" || child.ContextMode != "fresh" {
		t.Fatalf("delegation mode = %q/%q", child.RunMode, child.ContextMode)
	}
	if res.Text != "found KX-8842" {
		t.Fatalf("run text = %q, child message overwrote the parent's", res.Text)
	}
	if res.Events != len(events) {
		t.Fatalf("emitted %d events, result says %d", len(events), res.Events)
	}

	var start *executor.Event
	childKinds := map[string]bool{}
	for i := range events {
		if events[i].SessionID != "child-1" {
			continue
		}
		childKinds[events[i].Kind] = true
		if events[i].Kind == executor.KindSession {
			start = &events[i]
		}
	}
	for _, kind := range []string{executor.KindSession, executor.KindUsage, executor.KindMessage, executor.KindTurnEnd, executor.KindSessionEnd} {
		if !childKinds[kind] {
			t.Fatalf("child journal missing %s: %+v", kind, childKinds)
		}
	}
	if start == nil || start.ParentSessionID == "" || start.ParentToolCallID != "call-child" {
		t.Fatalf("child SessionStarted lost its parent link: %+v", start)
	}
	if start.RunMode != "background" || start.ContextMode != "fresh" {
		t.Fatalf("child SessionStarted lost its delegation mode: %+v", start)
	}
	if start.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("child start activity = %q, want active", start.SessionActivity)
	}
	if res.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("settled child activity = %q, want ended", res.SessionActivity)
	}
	var parentEnd *executor.Event
	for i := range events {
		if events[i].SessionID != "child-1" && events[i].Kind == executor.KindTurnEnd {
			parentEnd = &events[i]
		}
	}
	if parentEnd == nil || parentEnd.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("parent terminal did not carry the child state: %+v", parentEnd)
	}
}

func TestRunRecordsChildDelegationModes(t *testing.T) {
	for _, tc := range []struct {
		name, run, context string
	}{
		{"sync", "foreground", "fresh"},
		{"async", "background", "fresh"},
		{"fork", "background", "fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := runFakeChild(t, &fakeChild{tokens: 7, runMode: tc.run, contextMode: tc.context})
			if len(res.Children) != 1 {
				t.Fatalf("children = %+v", res.Children)
			}
			if res.Children[0].RunMode != tc.run || res.Children[0].ContextMode != tc.context {
				t.Fatalf("mode = %q/%q, want %q/%q", res.Children[0].RunMode, res.Children[0].ContextMode, tc.run, tc.context)
			}
		})
	}
}

func TestRunSettlesAtParentTerminalWithoutWaitingForLateChild(t *testing.T) {
	res, events := runFakeChild(t, &fakeChild{tokens: 13, late: true, terminalOnly: true})

	if res.Tokens != 5715 {
		t.Fatalf("run tokens = %d, want the parent total only", res.Tokens)
	}
	if len(res.Children) != 1 || res.Children[0].Ended {
		t.Fatalf("late child must stay observed-but-open: %+v", res.Children)
	}
	if res.Children[0].Closed {
		t.Fatalf("settling the parent closed the async child: %+v", res.Children[0])
	}
	if res.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("settled run with an open child = %q, want active", res.SessionActivity)
	}
	for _, ev := range events {
		if ev.SessionID == "child-1" && ev.Kind == executor.KindTurnEnd {
			t.Fatalf("late child terminal was folded into the settled run: %+v", ev)
		}
	}
}

func TestRunIgnoresChildOutsideThisTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		child *fakeChild
	}{
		{"other-parent", &fakeChild{tokens: 99, parent: "other-parent"}},
		{"unseen-call", &fakeChild{tokens: 99, toolCall: "call-other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, events := runFakeChild(t, tc.child)
			if res.Tokens != 5715 || len(res.Children) != 0 || res.ChildUsage.Tokens != 0 {
				t.Fatalf("unrelated child entered the run: tokens=%d children=%+v childUsage=%+v", res.Tokens, res.Children, res.ChildUsage)
			}
			for _, ev := range events {
				if ev.SessionID == "child-1" {
					t.Fatalf("unrelated child event was journaled: %+v", ev)
				}
			}
		})
	}
}

func TestRunKeepsUnknownParentCoverageWithKnownChild(t *testing.T) {
	res, _ := runFakeChildHost(t, &fakeHost{child: &fakeChild{tokens: 11}, noParentUsage: true})
	if res.Tokens != 11 || res.UsageKnown {
		t.Fatalf("run total=%d known=%v, want child tokens with parent coverage unknown", res.Tokens, res.UsageKnown)
	}
	if len(res.Children) != 1 || !res.Children[0].Usage.UsageKnown || res.Children[0].Usage.Tokens != 11 {
		t.Fatalf("child coverage lost: %+v", res.Children)
	}
}

func TestRunKeepsChildUsageCoverage(t *testing.T) {
	res, _ := runFakeChild(t, &fakeChild{requests: 1, missing: 1})
	if res.ChildUsage.UsageRequests != 1 || res.ChildUsage.UsageMissing != 1 || res.ChildUsage.UsageKnown {
		t.Fatalf("child coverage = %+v", res.ChildUsage)
	}
	if res.UsageRequests != 1 || res.UsageMissing != 1 {
		t.Fatalf("run coverage = requests %d missing %d", res.UsageRequests, res.UsageMissing)
	}
	if !res.UsageKnown || res.Tokens != 5715 {
		t.Fatalf("run usage = known=%v tokens=%d", res.UsageKnown, res.Tokens)
	}
}

func TestChildTurnsKeepGenerationOnReusedTurnID(t *testing.T) {
	child := &childSession{SessionID: "child-1", ParentToolCallID: "call-child"}
	child.observe(executor.Event{Kind: executor.KindTurnStart, TurnID: "t1"})
	child.observe(executor.Event{Kind: executor.KindUsage, TurnID: "t1", Tokens: 5, UsageRequests: 1})
	child.observe(executor.Event{Kind: executor.KindTurnEnd, TurnID: "t1", Tokens: 5, UsageRequests: 1})
	child.observe(executor.Event{Kind: executor.KindTurnStart, TurnID: "t1"})
	child.observe(executor.Event{Kind: executor.KindUsage, TurnID: "t1", Tokens: 7, UsageRequests: 1})
	child.observe(executor.Event{Kind: executor.KindTurnEnd, TurnID: "t1", Tokens: 7, UsageRequests: 1})

	snap := child.snapshot()
	if snap.Usage.Tokens != 12 {
		t.Fatalf("child usage = %+v, want 5 + 7", snap.Usage)
	}
	if len(snap.Turns) != 2 || snap.Turns[0].Generation != 0 || snap.Turns[1].Generation != 1 {
		t.Fatalf("turns = %+v, want generation 0 and 1", snap.Turns)
	}
	if snap.Turns[0].Usage.Tokens != 5 || snap.Turns[1].Usage.Tokens != 7 {
		t.Fatalf("turn usage = %+v / %+v", snap.Turns[0].Usage, snap.Turns[1].Usage)
	}
}

func TestRunReportsSettleCursorAndParentCalls(t *testing.T) {
	res, _ := runFakeChild(t, &fakeChild{tokens: 11})
	if res.ObservationCursor == "" {
		t.Fatal("settled run lost its observation cursor")
	}
	found := false
	for _, call := range res.ParentToolCalls {
		if call == "call-child" {
			found = true
		}
	}
	if !found {
		t.Fatalf("parent tool calls = %v, want call-child", res.ParentToolCalls)
	}
	if len(res.Children) != 1 || len(res.Children[0].Turns) == 0 {
		t.Fatalf("child turns not reported: %+v", res.Children)
	}
}

func TestRunAcceptsTurnEventsUnderTheRootParent(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work), rootParent: "root-base"}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "scan the host", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) }); err != nil {
		t.Fatal(err)
	}
	var call, result bool
	for _, ev := range events {
		if ev.SessionID == "root-base" {
			t.Fatalf("root alias leaked as a session id: %+v", ev)
		}
		if ev.Kind == executor.KindToolCall && ev.CallID == "call-root" {
			call = true
		}
		if ev.Kind == executor.KindToolResult && ev.CallID == "call-root" {
			result = true
		}
		if ev.CallID == "call-stale" {
			t.Fatalf("an event from another turn was accepted through the root alias: %+v", ev)
		}
	}
	if !call || !result {
		t.Fatalf("turn events under the root parent were dropped: call=%v result=%v", call, result)
	}
}

func TestRunRootSessionKeepsNoDelegationParent(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work), rootParent: "root-base"}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "scan the host", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) }); err != nil {
		t.Fatal(err)
	}
	root := ""
	for _, ev := range events {
		if ev.Kind != executor.KindSession {
			continue
		}
		root = ev.SessionID
		if ev.ParentSessionID != "" || ev.ParentToolCallID != "" {
			t.Fatalf("root SessionStarted kept runtime lineage as delegation: %+v", ev)
		}
	}
	if root == "" {
		t.Fatalf("root SessionStarted was dropped from the journal: %+v", events)
	}
}

func TestRunReportsObservationStartCursor(t *testing.T) {
	res, _ := runFakeChild(t, &fakeChild{tokens: 11})
	if !res.ObservationStartKnown {
		t.Fatal("run did not report an observation start cursor")
	}
	if res.ObservationStartCursor != "" {
		t.Fatalf("start cursor = %q, want the fresh session's empty cursor", res.ObservationStartCursor)
	}
}
