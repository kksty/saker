package api

import (
	"log"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

var contextLimitMarkers = []string{
	"context_window_exhausted",
	"context_length_exceeded",
	"maximum context length",
	"prompt is too long",
	"input is too long",
	"exceeds the context window",
	"exceeded the context window",
	"input length and",
	"context overflow",
	"too many tokens",
	"上下文长度",
	"上下文窗口",
}

func contextLimitFailure(res executor.Result, runErr error, reason, journalEvidence string) bool {
	failed := runErr != nil || res.ExitCode != 0 || res.IsError ||
		strings.EqualFold(strings.TrimSpace(res.StopReason), "error")
	if !failed {
		return false
	}
	text := strings.ToLower(strings.Join([]string{
		res.Output, res.StopReason, reason, journalEvidence,
	}, "\n"))
	for _, marker := range contextLimitMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func (s *Server) armSlimRetry(intentID string) {
	s.slimRetryMu.Lock()
	defer s.slimRetryMu.Unlock()
	if s.slimRetryFor == nil {
		s.slimRetryFor = map[string]bool{}
	}
	s.slimRetryFor[intentID] = true
}

func (s *Server) takeSlimRetry(intentID string) bool {
	s.slimRetryMu.Lock()
	defer s.slimRetryMu.Unlock()
	if !s.slimRetryFor[intentID] {
		return false
	}
	delete(s.slimRetryFor, intentID)
	return true
}

func (s *Server) clearSlimRetry(intentID string) {
	s.slimRetryMu.Lock()
	delete(s.slimRetryFor, intentID)
	s.slimRetryMu.Unlock()
}

func (s *Server) retryWithSlimPrompt(oldRunID, intentID, reason string) {
	cur, ok := s.Store.GetIntent(intentID)
	if !ok || cur.Status != model.StatusPending || cur.StoppedBy != "" || cur.StoppedReason == "" || cur.RunID != oldRunID {
		return
	}
	const warning = "harness 报告上下文超限：已自动改用精简任务书重试一次（可选摘要转 id/API 指针，硬约束与「事实写入」规则保留）"
	if _, err := s.Store.UpdateRun(oldRunID, func(r *model.Run) {
		appendRunWarning(r, warning)
	}); err != nil {
		log.Printf("run %s: 记录上下文精简重试警告失败：%v", oldRunID, err)
	}
	if err := s.appendEvent(oldRunID, map[string]any{
		"kind": "context_slim_retry", "at": time.Now(), "intent_id": intentID,
		"from_run": oldRunID, "reason": clipRunes(reason, 300),
	}); err != nil {
		log.Printf("run %s: 记录上下文精简重试事件失败：%v", oldRunID, err)
	}
	release := s.reserveIntent(intentID)
	defer release()
	s.armSlimRetry(intentID)
	runID, err := s.startRunWith(intentID, "", "", false, false)
	if err != nil {
		s.clearSlimRetry(intentID)
		log.Printf("上下文精简重试 %s: 新会话启动失败：%v", intentID, err)
		return
	}
	log.Printf("run %s: 上下文超限，已用精简任务书重试 run %s", oldRunID, runID)
}
