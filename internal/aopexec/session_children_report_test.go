package aopexec

// A stopped run that leaves a background subagent working must say so.
//
// The harness ends a subagent session only when its parent session closes, so a
// parked/canceled intent run asks the host to close the subagents it leaves
// running. That close is a request: a background subagent can accept it and keep
// working. The stop waits childCloseWait for the session terminal and, before
// this test, simply returned when the wait expired — so on 2026-12-12 the parked
// run r_ubdgfto settled at 23:48:32 while its background analysis kept emitting
// events until 23:57:33 (+541s), and the journal, the run's warning list and the
// review package carried nothing about it. The record now rides the existing
// channels: an error journal line (kind=error, text names the session and the
// wait) plus ev.Warning, which appendRunEvent maps onto run.Warnings.
//
// The state stays honest: SessionActivity remains "active" and no session-end is
// invented. A subagent whose session does end inside the wait stays quiet.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// runStoppedWithChild parks a run once its subagent has been observed, using the
// given host fixture, and returns the emitted events and the run result.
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

	// The stop asked the host to end the subagent: this is the request whose
	// expiry used to be silent.
	h.mu.Lock()
	closed := slices.Clone(h.closedIDs)
	h.mu.Unlock()
	if !slices.Equal(closed, []string{"child-1"}) {
		t.Fatalf("closed sessions = %v, want the working subagent", closed)
	}

	// No fake terminal: the subagent's session never ended, so the run must not
	// claim it did, and its activity must still read "active".
	for _, ev := range events {
		if ev.Kind == executor.KindSessionEnd && ev.SessionID == "child-1" {
			t.Fatalf("the stop invented a session end for the still-working subagent")
		}
	}
	if res.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("session activity = %q, want %q (the subagent never ended)", res.SessionActivity, executor.SessionActivityActive)
	}

	// Exactly one observable record, and it goes through both existing channels:
	// the journal error line and the run-warning field (ev.Warning).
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
	// The warning must name what the subagent was still doing when the wait
	// expired (the fake publishes one more child message on the stuck close).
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
