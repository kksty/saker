package aopexec

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/executor"
)

// runFakeChild runs one fake turn with the given child fixture and returns the
// result plus every event the executor emitted.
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
	// A child's assistant message must not replace the parent turn's own account.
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

// The parent turn is the run's business result: the executor must settle there,
// not wait for an async child. A terminal that arrives after it is deliberately
// left to the later observation/backfill path; this test pins that boundary so a
// future projection cannot silently change the settlement timing.
func TestRunSettlesAtParentTerminalWithoutWaitingForLateChild(t *testing.T) {
	res, events := runFakeChild(t, &fakeChild{tokens: 13, late: true, terminalOnly: true})

	if res.Tokens != 5715 {
		t.Fatalf("run tokens = %d, want the parent total only", res.Tokens)
	}
	if len(res.Children) != 1 || res.Children[0].Ended {
		t.Fatalf("late child must stay observed-but-open: %+v", res.Children)
	}
	for _, ev := range events {
		if ev.SessionID == "child-1" && ev.Kind == executor.KindTurnEnd {
			t.Fatalf("late child terminal was folded into the settled run: %+v", ev)
		}
	}
}

// A child whose SessionStarted names a different parent, or a parent tool call
// this run never saw, is not this run's work. Its usage must not enter the run.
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

// A child that reports model calls but no token usage keeps its own coverage
// unknown; the run total stays the parent's reported total and the missing count
// is preserved instead of being read as a measured zero.
// A known child must not turn an unknown parent into a measured run: the run's
// Known flag describes the parent session's coverage, while the child retains
// its own coverage and tokens.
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
