package api

import (
	"context"
	"path/filepath"
	"time"

	"github.com/kksty/saker/internal/model"
)

const drainWindowCeiling = 90 * time.Second

const drainPollInterval = 50 * time.Millisecond

const drainNoticeTimeout = 10 * time.Second

const drainReason = "停机收尾：有界证据窗口结束，取消运行（保留原始 stop_reason，未重放外部动作）"

func (s *Server) BeginDrain() {
	if s.Lifecycle != nil {
		s.Lifecycle.BeginDrain()
	} else {
		s.closing.Store(true)
	}
}

func (s *Server) DrainRunning(ctx context.Context, timeout time.Duration) (int, error) {
	cause, reason := model.CancelCauseRestart, drainReason
	if ctx == nil {
		ctx = context.Background()
	}
	if s.Store == nil || s.Lifecycle == nil {
		return 0, nil
	}
	window := timeout
	if window <= 0 || window > drainWindowCeiling {
		window = drainWindowCeiling
	}
	live := s.drainableRuns()
	if len(live) == 0 {
		return 0, nil
	}
	deadline := time.Now().Add(window)
	timer := time.NewTimer(window)
	defer timer.Stop()
	ticker := time.NewTicker(drainPollInterval)
	defer ticker.Stop()
	for _, r := range live {
		if r.Purpose != "" || r.IntentID == "" {
			continue
		}
		remaining := time.Until(deadline)
		if remaining <= 0 || ctx.Err() != nil {
			break
		}
		workDir := filepath.Join(s.CaseRoot, r.IntentID)
		noticeCtx, cancel := context.WithTimeout(ctx, min(drainNoticeTimeout, remaining))
		_, _ = s.deliverCleanupNotice(noticeCtx, r.ID, r.IntentID, workDir, remaining)
		cancel()
	}
wait:
	for {
		if len(s.drainableRuns()) == 0 {
			return 0, ctx.Err()
		}
		select {
		case <-ctx.Done():
			break wait
		case <-timer.C:
			break wait
		case <-ticker.C:
		}
	}
	canceled := 0
	for _, r := range s.drainableRuns() {
		if err := s.CancelRunWithCause(r.ID, cause, reason); err != nil {
			continue
		}
		canceled++
	}
	return canceled, ctx.Err()
}

func (s *Server) drainableRuns() []model.Run {
	out := []model.Run{}
	for _, r := range s.Store.Runs() {
		if r.Status == model.RunRunning && s.Lifecycle.RunActive(r.ID) {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) ReconcileAfterRestart(ctx context.Context) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.Store == nil || s.Lifecycle == nil {
		return 0, nil
	}
	var live []model.Run
	for _, r := range s.Store.Runs() {
		if r.Status == model.RunRunning {
			live = append(live, r)
		}
	}
	n, err := s.Lifecycle.ReconcileAfterRestart()
	if s.Metrics != nil {
		for _, before := range live {
			cur, ok := s.Store.GetRun(before.ID)
			if !ok || cur.Status != model.RunCanceled {
				continue
			}
			s.Metrics.Cancel(before.ID, model.CancelCauseRestart, cur.ExitReason, before.StopReason)
		}
	}
	return n, err
}
