package api

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/model"
)

const cleanupNotice = "运行机制通知：本轮已进入有界证据收尾阶段（超时预算或停机窗口临近）。停止新增探测，先读工具结果里已落盘的命令输出原件（结果给出输出文件路径时按路径读取）；保留已取得的工具原件与证据，把能按原件复核的观察按「事实写入」的写法提交并更新 worker-note，标明仍未完成或结果未知的部分，然后结束本轮。推测和残余日志摘要不自动成为事实；授权与验收口径不变。"

func cleanupReserve(remaining time.Duration) time.Duration {
	if remaining <= 0 {
		return 0
	}
	reserve := remaining / 10
	if reserve < 60*time.Second {
		reserve = 60 * time.Second
	}
	if reserve > 300*time.Second {
		reserve = 300 * time.Second
	}
	if reserve > remaining/2 {
		reserve = remaining / 2
	}
	return reserve
}

func (s *Server) startCleanupWindow(ctx context.Context, runID, intentID, workDir string) func() {
	deadline, ok := ctx.Deadline()
	if !ok || s.Timeout <= 0 || (s.Say == nil && s.SayEvent == nil) {
		return func() {}
	}
	remaining := time.Until(deadline)
	reserve := cleanupReserve(remaining)
	if reserve <= 0 {
		return func() {}
	}
	stopCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(remaining - reserve)
		defer timer.Stop()
		select {
		case <-stopCtx.Done():
			return
		case <-timer.C:
		}
		if stopCtx.Err() != nil {
			return
		}
		_, _ = s.deliverCleanupNotice(stopCtx, runID, intentID, workDir, time.Until(deadline))
	}()
	return func() { stop(); <-done }
}

func (s *Server) deliverCleanupNotice(ctx context.Context, runID, intentID, workDir string, remaining time.Duration) (string, error) {
	if s.Say == nil && s.SayEvent == nil {
		return "", nil
	}
	if ctx.Err() != nil {
		return "", nil
	}
	in, ok := s.Store.GetIntent(intentID)
	if !ok || in.RunID != runID {
		return "", nil
	}
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunRunning {
		return "", nil
	}
	sess, ok := aopexec.ReadSessionForRunLegacy(filepath.Clean(workDir), run.ID, run.SessionID, run.StartedAt)
	if !ok || strings.TrimSpace(sess.Session) == "" {
		return "", nil
	}
	claimed := false
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		if r.CleanupPhase != "" {
			return
		}
		r.CleanupPhase = "requested"
		claimed = true
	}); err != nil {
		return "", err
	}
	if !claimed {
		return "", nil
	}
	var receipt string
	var err error
	meta := DeliveryMeta{From: "ledger", Kind: "notice"}
	if s.SayEvent != nil {
		receipt, err = s.SayEvent(ctx, in, sess, cleanupNotice, true, "cleanup:"+runID, meta)
	} else {
		receipt, err = s.Say(ctx, in, sess, cleanupNotice, true, meta)
	}
	phase := "accepted"
	detail := ""
	if err != nil {
		phase = "delivery_failed"
		detail = err.Error()
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { r.CleanupPhase = phase })
	s.appendEventLogged(runID, "cleanup", map[string]any{"kind": "cleanup", "at": time.Now(), "phase": phase, "receipt": receipt, "error": s.redactSecrets(detail), "remaining_ms": remaining.Milliseconds()})
	return phase, err
}
