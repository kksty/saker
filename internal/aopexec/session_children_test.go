package aopexec

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func childStart(id, parent, call string) *pb.Event {
	return &pb.Event{SessionId: id, Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{
		ParentSessionId: parent, ParentToolCallId: call,
	}}}
}

func childTurnStarted(id string) *pb.Event {
	return &pb.Event{SessionId: id, TurnId: "turn", Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}}
}

func childTurnEnded(id string) *pb.Event {
	return &pb.Event{SessionId: id, TurnId: "turn", Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "completed"}}}
}

func childSessionEnded(id string) *pb.Event {
	return &pb.Event{SessionId: id, Payload: &pb.Event_SessionEnded{SessionEnded: &pb.SessionEnded{Reason: "completed"}}}
}

// The timeline is read for one answer: which subagents of this session are
// still working. A subagent that finished its turn is idle (its session stays
// for follow-ups), a closed one is gone, and the runtime session the harness
// files under the root carries no spawning tool call and is not a subagent.
func TestOpenChildSessionsListsOnlyWhatIsStillWorking(t *testing.T) {
	timeline := []*pb.Event{
		childStart("running", "parent-1", "call-1"), childTurnStarted("running"),
		childStart("finished", "parent-1", "call-2"), childTurnStarted("finished"), childTurnEnded("finished"),
		childStart("closed", "parent-1", "call-3"), childTurnStarted("closed"), childTurnEnded("closed"), childSessionEnded("closed"),
		childStart("other-parent", "parent-2", "call-4"), childTurnStarted("other-parent"),
		{SessionId: "parent-1", Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{ParentSessionId: "root"}}},
	}
	if got := openChildSessions(timeline, "parent-1"); !slices.Equal(got, []string{"running"}) {
		t.Fatalf("working subagents = %v, want [running]", got)
	}
}

// The hub archives a grandchild's events on the root timeline, and its
// SessionStarted names the native child, not the root. Matching only direct
// children would leave nested subagents running after a park.
func TestOpenChildSessionsFollowsTheArchivedParentChain(t *testing.T) {
	timeline := []*pb.Event{
		childStart("child", "parent-1", "call-1"),
		childStart("grandchild", "child", "call-2"), childTurnStarted("grandchild"),
		childStart("idle-grandchild", "child", "call-3"), childTurnStarted("idle-grandchild"), childTurnEnded("idle-grandchild"),
	}
	if got := openChildSessions(timeline, "parent-1"); !slices.Equal(got, []string{"grandchild"}) {
		t.Fatalf("working nested subagents = %v, want [grandchild]", got)
	}
}

// A subagent session outlives the turn that spawned it: the harness ends it
// only with the parent session, and an intent run keeps its session for a later
// continuation. Before this test a parked or canceled run left its background
// subagent working with no run left to read it, and the subagent's events kept
// landing on the settled run (2026-12-11, the ch7 park: an offline analysis ran
// on for minutes after the intent was parked). A steer keeps the subagent — the
// next run continues the session and reads its report — and so does a commander
// round, whose next round is on the same session.
func TestStoppedRunEndsTheSubagentsItLeavesWorking(t *testing.T) {
	park := executor.StoppedCause{Cause: model.CancelCausePark, Reason: "先停放"}
	for _, tc := range []struct {
		name       string
		purpose    string
		cause      error // nil: a cancel that recorded no cause, like a dispatch deadline
		wantClosed bool
	}{
		{name: "park", cause: park, wantClosed: true},
		{name: "cancel without a recorded cause", wantClosed: true},
		{name: "steer", cause: executor.StoppedCause{Cause: model.CancelCauseSteer}},
		{name: "commander round", purpose: "commander", cause: park},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{sessions: map[string]bool{}, hold: true, child: &fakeChild{}}
			ex, done := newFake(t, h)
			defer done()

			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var events []executor.Event
			res, err := ex.Run(ctx, executor.Request{
				IntentID: "i1", Prompt: "x", WorkDir: t.TempDir(), Purpose: tc.purpose,
			}, func(ev executor.Event) {
				events = append(events, ev)
				if ev.Kind == executor.KindSession && ev.ParentToolCallID != "" {
					// The subagent is registered: stop the run the way the
					// control plane does.
					cancel(tc.cause)
				}
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("want context.Canceled, got %v (%+v)", err, res)
			}

			h.mu.Lock()
			closed := slices.Clone(h.closedIDs)
			h.mu.Unlock()
			var gaps []string
			for _, ev := range events {
				if ev.Kind == executor.KindError {
					gaps = append(gaps, ev.Text)
				}
			}
			if len(gaps) > 0 {
				t.Fatalf("the stop reported gaps: %v", gaps)
			}
			if !tc.wantClosed {
				if len(closed) != 0 {
					t.Fatalf("closed sessions = %v, want none: the session continues and the next turn reads the subagent", closed)
				}
				if res.SessionActivity != executor.SessionActivityActive {
					t.Fatalf("session activity = %q, want the subagent still working", res.SessionActivity)
				}
				return
			}
			if !slices.Equal(closed, []string{"child-1"}) {
				t.Fatalf("closed sessions = %v, want the working subagent", closed)
			}
			// Its terminals are journaled like any other child event, so the run
			// ends with the subagent observed as ended, not as still working.
			ended := false
			for _, ev := range events {
				if ev.Kind == executor.KindSessionEnd && ev.SessionID == "child-1" {
					ended = true
				}
			}
			if !ended || res.SessionActivity != executor.SessionActivityEnded {
				t.Fatalf("subagent terminal journaled = %v, activity = %q, want its session end and %q", ended, res.SessionActivity, executor.SessionActivityEnded)
			}
		})
	}
}

// A continuation subscribes after its cursor, so a subagent an earlier turn of
// the same session spawned never appears in this run's stream: the run cannot
// list it, yet a later park of the same intent has to end it too. The session's
// timeline on the host is where it is read.
func TestStoppedContinuationEndsSubagentsFromEarlierTurns(t *testing.T) {
	h := &fakeHost{
		sessions: map[string]bool{"s-old": true},
		hold:     true,
		child:    &fakeChild{sessionID: "child-now"},
		timeline: []*pb.Event{
			{SessionId: "s-old", TurnId: "turn-old", Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: "call-old", Name: "subagent", Kind: "subagent"}}},
			func() *pb.Event {
				ev := childStart("child-old", "s-old", "call-old")
				ev.Extensions = []*anypb.Any{delegationExtension(t, "background", "fresh")}
				return ev
			}(),
			childTurnStarted("child-old"),
			// A subagent that finished its turn is idle: it stays for follow-ups.
			{SessionId: "s-old", TurnId: "turn-old", Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: "call-done", Name: "subagent", Kind: "subagent"}}},
			childStart("child-done", "s-old", "call-done"), childTurnStarted("child-done"), childTurnEnded("child-done"),
		},
	}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: ex.BaseURL, Agent: "local", Session: "s-old"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var events []executor.Event
	_, err := ex.Run(ctx, executor.Request{IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true}, func(ev executor.Event) {
		events = append(events, ev)
		if ev.Kind == executor.KindSession && ev.ParentToolCallID != "" {
			cancel(executor.StoppedCause{Cause: model.CancelCausePark})
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}

	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-now", "child-old"}) {
		t.Fatalf("closed sessions = %v, want this turn's subagent and the earlier turn's, not the idle one", closed)
	}
	for _, ev := range events {
		if ev.Kind == executor.KindError {
			t.Fatalf("the stop reported a gap: %s", ev.Text)
		}
	}
}

// Only the subagents still working are ended. One that finished its turn is
// idle — its session stays for follow-ups — and it must not hold the stop
// either: waiting for a session end that never comes would cost the full drain.
// The working subagent's tool call and start reach the run after it has asked
// for the stop, so the cancel drain reads them: a call read there must still
// bind the child start that names it, or the stop would miss a subagent the run
// was shown.
func TestStopEndsWorkingSubagentsOnlyAndIsNotHeldByIdleOnes(t *testing.T) {
	h := &fakeHost{
		sessions:      map[string]bool{},
		hold:          true,
		spawnOnCancel: true,
		child:         &fakeChild{sessionID: "child-working"},
		idleChild:     &fakeChild{sessionID: "child-idle", parentCall: "call-idle"},
	}
	ex, done := newFake(t, h)
	defer done()

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	start := time.Now()
	var sawIdle bool
	_, err := ex.Run(ctx, executor.Request{IntentID: "i1", Prompt: "x", WorkDir: t.TempDir()}, func(ev executor.Event) {
		if ev.Kind == executor.KindTurnEnd && ev.SessionID == "child-idle" {
			sawIdle = true
			cancel(executor.StoppedCause{Cause: model.CancelCausePark})
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if !sawIdle {
		t.Fatal("the idle subagent was never observed")
	}

	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-working"}) {
		t.Fatalf("closed sessions = %v, want only the working subagent", closed)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("the stop took %s: an idle subagent must not hold it for the whole drain", elapsed)
	}
}

// The timeline read can fail. The subagents this turn spawned are still ended —
// they do not depend on it — and the ones that could not be checked are reported
// on the run, never assumed absent.
func TestStoppedContinuationReportsATimelineItCouldNotRead(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{"s-old": true}, hold: true, child: &fakeChild{}, timelineFail: true}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: ex.BaseURL, Agent: "local", Session: "s-old"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var events []executor.Event
	if _, err := ex.Run(ctx, executor.Request{IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true}, func(ev executor.Event) {
		events = append(events, ev)
		if ev.Kind == executor.KindSession && ev.ParentToolCallID != "" {
			cancel(executor.StoppedCause{Cause: model.CancelCausePark})
		}
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}

	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-1"}) {
		t.Fatalf("closed sessions = %v, want this turn's subagent regardless of the timeline", closed)
	}
	var gaps []string
	for _, ev := range events {
		if ev.Kind == executor.KindError {
			gaps = append(gaps, ev.Text)
		}
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0], "停止时没能结束子会话") {
		t.Fatalf("reported gaps = %v, want the one about the subagents that could not be checked", gaps)
	}
}
