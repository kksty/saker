package lifecycle

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func adoptTestRun(t *testing.T, h *harness) (model.Run, context.Context, func()) {
	t.Helper()
	in := h.createIntent(t, "接续观察的意图")
	run, err := h.store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	release := h.svc.AdoptRun(run.ID, cancel)
	t.Cleanup(release)
	return run, ctx, release
}

func waitCanceled(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancel handle was not fired")
	}
}

func TestAdoptRunKeepsTheCrashSweepAwayAndReleaseCleansTheRegistry(t *testing.T) {
	h := newHarness(t)
	run, _, release := adoptTestRun(t, h)
	if !h.svc.RunActive(run.ID) {
		t.Fatal("adopted run has no live handle")
	}
	if n, err := h.svc.ReconcileAfterRestart(); err != nil || n != 0 {
		t.Fatalf("reconcile settled an adopted row: n=%d err=%v", n, err)
	}
	row, _ := h.store.GetRun(run.ID)
	if row.Status != model.RunRunning {
		t.Fatalf("adopted run status = %s, want running", row.Status)
	}

	if err := h.svc.CancelRunWithCause(run.ID, model.CancelCausePause, "暂停项目"); err != nil {
		t.Fatalf("cancel adopted run: %v", err)
	}
	if cause := h.svc.CancelCause(run.ID); cause != model.CancelCausePause {
		t.Fatalf("cause = %q, want pause", cause)
	}
	if reason := h.svc.CancelReason(run.ID); reason != "暂停项目" {
		t.Fatalf("reason = %q", reason)
	}
	release()
	release()
	if h.svc.RunActive(run.ID) {
		t.Fatal("release left the cancel handle behind")
	}
	if cause, reason := h.svc.CancelCause(run.ID), h.svc.CancelReason(run.ID); cause != "" || reason != "" {
		t.Fatalf("release left registry state: %q/%q", cause, reason)
	}
	if n, err := h.svc.ReconcileAfterRestart(); err != nil || n != 1 {
		t.Fatalf("post-release reconcile = %d/%v, want the row settled", n, err)
	}
}

func TestAdoptRunHonorsClosingAndDeletingButNotPause(t *testing.T) {
	t.Run("closing", func(t *testing.T) {
		h := newHarness(t)
		h.closing.Store(true)
		run, ctx, _ := adoptTestRun(t, h)
		waitCanceled(t, ctx)
		if cause := h.svc.CancelCause(run.ID); cause != model.CancelCauseRestart {
			t.Fatalf("close cause = %q, want restart", cause)
		}
	})
	t.Run("deleting", func(t *testing.T) {
		h := newHarness(t)
		h.deleting.Store(true)
		run, ctx, _ := adoptTestRun(t, h)
		waitCanceled(t, ctx)
		if cause := h.svc.CancelCause(run.ID); cause != model.CancelCauseProjectStop {
			t.Fatalf("delete cause = %q, want project_stop", cause)
		}
	})
	t.Run("paused", func(t *testing.T) {
		h := newHarness(t)
		h.paused.Store(true)
		run, ctx, _ := adoptTestRun(t, h)
		select {
		case <-ctx.Done():
			t.Fatal("a paused project canceled a host turn that is already running")
		case <-time.After(50 * time.Millisecond):
		}
		if !h.svc.RunActive(run.ID) {
			t.Fatal("adopted run lost its handle while paused")
		}
	})
}

func TestAdoptRunIsReachableFromTheExistingCancelPaths(t *testing.T) {
	cases := []struct {
		name   string
		cause  string
		cancel func(h *harness, runID string) int
	}{
		{"operator", model.CancelCauseOperator, func(h *harness, runID string) int {
			if err := h.svc.CancelRun(runID); err != nil {
				t.Fatalf("operator cancel: %v", err)
			}
			return 1
		}},
		{"pause", model.CancelCausePause, func(h *harness, runID string) int {
			return h.svc.CancelProjectWorkWithCause(model.CancelCausePause, "项目暂停")
		}},
		{"delete", model.CancelCauseProjectStop, func(h *harness, runID string) int {
			return h.svc.CancelAllWithCause(model.CancelCauseProjectStop, "删除项目")
		}},
		{"shutdown", model.CancelCauseRestart, func(h *harness, runID string) int {
			return h.svc.BeginShutdown()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			run, ctx, _ := adoptTestRun(t, h)
			if n := tc.cancel(h, run.ID); n != 1 {
				t.Fatalf("canceled %d runs, want the adopted one", n)
			}
			waitCanceled(t, ctx)
			if cause := h.svc.CancelCause(run.ID); cause != tc.cause {
				t.Fatalf("cause = %q, want %q", cause, tc.cause)
			}
			if reason := h.svc.CancelReason(run.ID); strings.TrimSpace(reason) == "" {
				t.Fatal("cancel path recorded no reason")
			}
		})
	}
}
