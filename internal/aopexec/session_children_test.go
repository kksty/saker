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

func TestStoppedRunEndsTheSubagentsItLeavesWorking(t *testing.T) {
	park := executor.StoppedCause{Cause: model.CancelCausePark, Reason: "先停放"}
	for _, tc := range []struct {
		name       string
		purpose    string
		cause      error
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
