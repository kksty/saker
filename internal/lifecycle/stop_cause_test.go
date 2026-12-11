package lifecycle

import (
	"context"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// A park and a steer both cancel the run's turn, and the executor only has its
// own context to tell them apart: a parked run's subagent sessions have nobody
// left to read them and must end, a steered run's still belong to the session
// the next run continues. Before this test the registry held a bare cancel
// func, so the context carried context.Canceled for every stop alike and the
// executor could only keep or end subagents for all of them.
func TestCancelCarriesItsCauseToTheRunContext(t *testing.T) {
	for _, tc := range []struct{ cause, reason string }{
		{model.CancelCausePark, "先停放"},
		{model.CancelCauseSteer, "转续话（steer）"},
	} {
		t.Run(tc.cause, func(t *testing.T) {
			var seen executor.StoppedCause
			h := newHarness(t, func(h *harness) {
				h.dispatchOverride = func(ctx context.Context, _ model.Intent, _ string) {
					<-ctx.Done()
					seen = executor.StoppedCauseOf(ctx)
				}
			})
			in := h.createIntent(t, "带原因的停止")
			runID, err := h.svc.Start(in.ID, "", "", false, false, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := h.svc.CancelRunWithCause(runID, tc.cause, tc.reason); err != nil {
				t.Fatal(err)
			}
			waitChan(t, h.stopped, "the dispatched run to stop")
			if seen.Cause != tc.cause || seen.Reason != tc.reason {
				t.Fatalf("context cause = %+v, want cause %q reason %q", seen, tc.cause, tc.reason)
			}
		})
	}
}
