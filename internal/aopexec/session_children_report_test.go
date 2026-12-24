package aopexec

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func runStoppedWithChild(t *testing.T, h *fakeHost) (executor.Result, []executor.Event) {
	t.Helper()
	ex, done := newFake(t, h)
	defer done()

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var events []executor.Event
	res, err := ex.Run(ctx, executor.Request{IntentID: "i1", Prompt: "x", WorkDir: t.TempDir()}, func(ev executor.Event) {
		events = append(events, ev)
		if ev.Kind == executor.KindSession && ev.ParentToolCallID != "" {
			cancel(executor.StoppedCause{Cause: model.CancelCausePark, Reason: "先停放"})
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v (%+v)", err, res)
	}
	return res, events
}

func TestStoppedRunRecordsSubagentThatOutlivesTheCloseWait(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}, hold: true, child: &fakeChild{}, closeStuck: true}
	res, events := runStoppedWithChild(t, h)

	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-1"}) {
		t.Fatalf("closed sessions = %v, want the working subagent", closed)
	}

	for _, ev := range events {
		if ev.Kind == executor.KindSessionEnd && ev.SessionID == "child-1" {
			t.Fatalf("the stop invented a session end for the still-working subagent")
		}
	}
	if res.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("session activity = %q, want %q (the subagent never ended)", res.SessionActivity, executor.SessionActivityActive)
	}

	var reports []executor.Event
	for _, ev := range events {
		if ev.Kind == executor.KindError && ev.Warning != "" {
			reports = append(reports, ev)
		}
	}
	if len(reports) != 1 {
		t.Fatalf("observable close reports = %d, want exactly 1: %v", len(reports), reports)
	}
	report := reports[0]
	for _, want := range []string{"停止时没能结束子会话", "child-1", "没有收到会话结束", childCloseWait.String()} {
		if !strings.Contains(report.Text, want) {
			t.Fatalf("report %q does not name %q", report.Text, want)
		}
	}
	if !strings.Contains(report.Text, "最后一条子会话事件") {
		t.Fatalf("report %q does not carry the last child event time", report.Text)
	}
	if report.Warning != report.Text {
		t.Fatalf("warning channel = %q, want the same text as the journal line", report.Warning)
	}
}

func TestStoppedRunStaysQuietWhenTheSubagentSessionEnds(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}, hold: true, child: &fakeChild{}}
	res, events := runStoppedWithChild(t, h)

	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-1"}) {
		t.Fatalf("closed sessions = %v, want the working subagent", closed)
	}
	for _, ev := range events {
		if ev.Kind == executor.KindError {
			t.Fatalf("a normal close reported a gap: %s", ev.Text)
		}
		if ev.Warning != "" {
			t.Fatalf("a normal close wrote a run warning: %s", ev.Warning)
		}
	}
	if res.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("session activity = %q, want %q", res.SessionActivity, executor.SessionActivityEnded)
	}
}
