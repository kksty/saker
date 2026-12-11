package lifecycle

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// The idle guard reads the observed child-session state, not a tool-call count.
// An active child turn keeps the run alive; ended/no-child and unknown fall
// through to the normal idle rule. Unknown is said out loud in the cancel
// reason instead of being guessed as active.
func TestIdleGuardUsesObservedSessionActivity(t *testing.T) {
	for _, tc := range []struct {
		state      string
		wantCancel bool
	}{
		{executor.SessionActivityActive, false},
		{executor.SessionActivityEnded, true},
		{executor.SessionActivityUnknown, true},
		{"", true},
	} {
		t.Run(tc.state+"", func(t *testing.T) {
			h := newHarness(t)
			in := h.createIntent(t, "activity")
			_, run, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.store.UpdateRun(run.ID, func(r *model.Run) {
				r.StartedAt = time.Now().Add(-time.Hour)
				r.SessionActivity = tc.state
			}); err != nil {
				t.Fatal(err)
			}
			canceled := false
			h.svc.cancels[run.ID] = func(error) { canceled = true }
			h.svc.ReapIdle(time.Minute)
			got, _ := h.store.GetIntent(in.ID)
			stamped := got.StoppedBy == model.StopActorWatchdog
			if stamped != tc.wantCancel || canceled != tc.wantCancel {
				t.Fatalf("state %q: stamped=%v canceled=%v, want canceled=%v", tc.state, stamped, canceled, tc.wantCancel)
			}
			if tc.state == executor.SessionActivityUnknown && !strings.Contains(got.StoppedReason, "观测未知") {
				t.Fatalf("unknown state is not named in the reason: %q", got.StoppedReason)
			}
		})
	}
}
