package api

import (
	"errors"
	"log"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const maxRedispatches = 3

func interrupted(cause string) bool {
	switch cause {
	case "", model.CancelCauseWatchdog:
		return true
	}
	return false
}

func (s *Server) redispatchesUsed(intentID, exceptRunID string) int {
	n := 0
	for _, r := range s.Store.Runs() {
		if r.ID == exceptRunID {
			continue
		}
		if r.IntentID == intentID && r.Status == model.RunCanceled && interrupted(r.CancelCause) {
			n++
		}
	}
	return n
}

func (s *Server) redispatchAfterCancel(runID, intentID string) {
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseWatchdog {
		return
	}
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() {
		s.noteRedispatch(runID, intentID, 0, run.CancelCause, "skipped", "项目已暂停或正在关闭", "")
		return
	}
	s.redispatchOne(runID, intentID, run.CancelCause)
}

func (s *Server) redispatchInterrupted() {
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() {
		return
	}
	for _, in := range s.Store.ListIntents() {
		if in.Status != model.StatusPending || in.StoppedBy != "" || in.StoppedReason != "" ||
			in.Wait != nil || s.intentReserved(in.ID) || in.HandoffOperation != "" {
			continue
		}
		last, ok := s.Store.GetRun(in.RunID)
		if !ok || last.Status != model.RunCanceled {
			continue
		}
		if last.CancelCause != model.CancelCauseRestart && last.CancelCause != "" {
			continue
		}
		s.redispatchOne(last.ID, in.ID, last.CancelCause)
	}
}

func (s *Server) redispatchOne(runID, intentID, cause string) {
	in, ok := s.Store.GetIntent(intentID)
	skip := ""
	switch {
	case !ok:
		skip = "意图不存在"
	case in.StoppedBy != "" || in.StoppedReason != "":
		skip = "意图已被停止"
		if in.StoppedReason != "" {
			skip += "：" + in.StoppedReason
		}
	case in.HandoffOperation != "":
		skip = "交接进行中"
	case s.intentReserved(intentID):
		skip = "有显式重试或交接正在准备"
	case in.Wait != nil:
		skip = "意图仍有等待条件"
	case in.Status != model.StatusPending:
		skip = "当前意图状态为 " + in.Status
	}
	if skip != "" {
		s.noteRedispatch(runID, intentID, 0, cause, "skipped", skip, "")
		return
	}
	if in.RunID != "" {
		if live, ok := s.Store.GetRun(in.RunID); ok && live.Status == model.RunRunning {
			s.noteRedispatch(runID, intentID, 0, cause, "skipped", "意图已有在途运行 "+live.ID, "")
			return
		}
	}
	used := s.redispatchesUsed(intentID, runID)
	if used >= maxRedispatches {
		s.noteRedispatch(runID, intentID, used+1, cause, "skipped", "超过重派上限，留给指挥官决定", "")
		s.notifyDispatchFailure(intentID, "自动重派次数已用尽")
		return
	}
	successor, err := s.startRunAfterInterruption(intentID, runID, "", false)
	if errors.Is(err, store.ErrAutoRedispatchSkipped) {
		s.noteRedispatch(runID, intentID, used+1, cause, "skipped", err.Error(), "")
		s.notifyDispatchFailure(intentID, err.Error())
		return
	}
	if err != nil {
		log.Printf("重派 %s（第 %d 次）：%v", intentID, used+1, err)
		s.noteRedispatch(runID, intentID, used+1, cause, "failed", err.Error(), "")
		s.notifyDispatchFailure(intentID, err.Error())
		return
	}
	s.clearDispatchFailure(intentID)
	s.noteRedispatch(runID, intentID, used+1, cause, "started", "", successor)
}

func (s *Server) noteRedispatch(runID, intentID string, attempt int, cause, state, reason, successor string) {
	line := map[string]any{
		"kind": "run_redispatch", "at": time.Now(), "run_id": runID, "intent_id": intentID,
		"attempt": attempt, "cause": cause, "max": maxRedispatches, "state": state,
	}
	if successor != "" {
		line["successor_run_id"] = successor
	} else {
		reason = s.redactSecrets(reason)
		line["reason"] = reason
		if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
			r.RedispatchDisposition = &model.RedispatchDisposition{State: state, Reason: reason}
		}); err != nil {
			log.Printf("run %s: 保存重派结果失败：%v", runID, err)
		}
	}
	if err := s.appendJournalOnDisk(runID, line); err != nil {
		log.Printf("run %s: 记录重派失败：%v", runID, err)
	}
}
