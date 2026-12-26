package api

import (
	"log"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

const (
	pauseKindRunning           = "running"
	pauseKindWaitingHuman      = "waiting_human"
	pauseKindWaitingOther      = "waiting_other"
	pauseKindWaitingAction     = "waiting_action"
	pauseKindWaitingResume     = "waiting_resume"
	pauseKindCompletionStandby = project.PauseKindCompletionStandby
	pauseKindManualPause       = project.PauseKindManualPause
	pauseKindCommanderStandby  = project.PauseKindCommanderStandby
	pauseKindRestart           = project.PauseKindRestart
	pauseKindNotStarted        = project.PauseKindNotStarted
	pauseKindProviderFault     = "provider_fault"
	pauseKindUnrecorded        = "unrecorded"
)

const (
	pauseCauseManual       = "manual"
	pauseCauseCompletion   = "completion"
	stopReasonGoalAchieved = "goal_achieved"
	stopReasonBlocked      = "blocked"
	stopReasonLowValue     = "low_value"
	pauseCauseCommander    = "commander"
	pauseCauseRestart      = "restart"
	pauseCauseNotStarted   = "not_started"
)

type projectState struct {
	Paused        bool   `json:"paused"`
	Kind          string `json:"kind"`
	Reason        string `json:"reason,omitempty"`
	RecoveryError string `json:"restart_recovery_error,omitempty"`
}

func (s *Server) projectState() projectState {
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	return s.projectStateLocked()
}

func (s *Server) projectStateLocked() projectState {
	s.migrateLegacyCompletionStandbyLocked()
	st := projectState{Paused: s.paused.Load(), RecoveryError: s.restartRecoveryError}
	if s.Decider != nil {
		st.Reason = s.Decider.Status().PausedReason
	}
	if st.Paused {
		switch s.pauseCause {
		case pauseCauseCompletion:
			st.Kind = pauseKindCompletionStandby
		case pauseCauseCommander:
			st.Kind = pauseKindCommanderStandby
		case pauseCauseManual:
			st.Kind = pauseKindManualPause
		case pauseCauseRestart:
			st.Kind = pauseKindRestart
		case pauseCauseNotStarted:
			st.Kind = pauseKindNotStarted
		default:
			if s.Project != nil && !s.Project.IsPaused() {
				st.Kind = pauseKindProviderFault
			} else {
				st.Kind = pauseKindUnrecorded
			}
		}
		return st
	}
	st.Kind = pauseKindRunning
	if s.Store != nil {
		for _, in := range s.Store.ListIntents() {
			if in.Status == model.StatusWaiting {
				if in.Wait == nil || in.Wait.WakePending || (in.Wait.Operator != nil && in.Wait.Operator.CompletedAt != nil) {
					if st.Kind == pauseKindRunning {
						st.Kind = pauseKindWaitingResume
					}
					continue
				}
				if in.Wait != nil && in.Wait.Operator != nil && in.Wait.Operator.CompletedAt == nil {
					st.Kind = pauseKindWaitingHuman
					break
				}
				if in.Wait != nil && len(in.Wait.Actions) > 0 {
					st.Kind = pauseKindWaitingAction
				} else if st.Kind == pauseKindRunning {
					st.Kind = pauseKindWaitingOther
				}
			}
		}
	}
	return st
}

func (s *Server) migrateLegacyCompletionStandbyLocked() bool {
	return s.clearLegacyCompletionStandbyLocked(false)
}

func (s *Server) clearLegacyCompletionStandbyLocked(allowUnread bool) bool {
	if s == nil || !s.paused.Load() || s.closeout.Load() || s.deleting.Load() {
		return false
	}
	completionCause := s.pauseCause == pauseCauseCompletion
	if !completionCause {
		if s.pauseCause != "" || s.Project == nil || !s.Project.IsPaused() || s.Project.PauseKindOf() != pauseKindCompletionStandby {
			return false
		}
	}
	if s.restartRecoveryError != "" {
		return false
	}
	facts := s.projectFactsLocked()
	if allowUnread {
		if !facts.completionReady() {
			return false
		}
	} else if !facts.completionIdle() {
		return false
	}
	if err := s.setProjectPausedKind(false, ""); err != nil {
		log.Printf("旧完成待命迁移为完成空闲失败：%v", err)
		return false
	}
	s.SetPaused(false)
	s.pauseCause = ""
	if s.Decider != nil {
		s.Decider.Resume()
	}
	return true
}

func (s *Server) PrepareForOperatorMessage() {
	if s == nil || s.closing.Load() || s.deleting.Load() {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.clearLegacyCompletionStandbyLocked(true)
}

func (s *Server) CompletionIdle() {
	if s == nil || s.closing.Load() || s.deleting.Load() {
		return
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	s.migrateLegacyCompletionStandbyLocked()
}

func (s *Server) MigrateLegacyCompletionStandby() bool {
	if s == nil || s.closing.Load() || s.deleting.Load() {
		return false
	}
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	return s.migrateLegacyCompletionStandbyLocked()
}

func (s *Server) nativeRequestAttention() bool {
	if s == nil || s.Store == nil {
		return false
	}
	for _, reason := range s.Store.CommanderAttention().Reasons {
		if reason.Code == "native_request" {
			return true
		}
	}
	return false
}

type resumeScope struct {
	GoalID    string
	Statement string
}

func (s *Server) setResumeScope(scope resumeScope) {
	if s == nil || strings.TrimSpace(scope.GoalID) == "" {
		return
	}
	s.scopeMu.Lock()
	defer s.scopeMu.Unlock()
	sc := scope
	s.resumeScope = &sc
}

func (s *Server) consumeResumeScope() *resumeScope {
	if s == nil {
		return nil
	}
	s.scopeMu.Lock()
	defer s.scopeMu.Unlock()
	sc := s.resumeScope
	s.resumeScope = nil
	return sc
}

func (s *Server) goalsClosed() bool {
	if s == nil || s.Store == nil {
		return false
	}
	goals := s.Store.Goals()
	if len(goals) == 0 {
		return false
	}
	active := 0
	for _, g := range goals {
		if g.Closed {
			continue
		}
		active++
		if !g.Closed && (!g.Met || g.ReceiptStale) {
			return false
		}
	}
	return active > 0
}

type operatorInputState struct {
	Messages int
	Notices  int
	Err      error
}

func (st operatorInputState) Queued() bool { return st.Err == nil && st.Messages > 0 }

func (st operatorInputState) Unreadable() bool { return st.Err != nil }

func (s *Server) operatorInputState() operatorInputState {
	if s == nil || s.Store == nil || s.NativeInbox == nil {
		return operatorInputState{}
	}
	msgs, err := s.NativeInbox(collab.CommanderID, s.Store.NativeInboxCursor(collab.CommanderID))
	if err != nil {
		return operatorInputState{Err: err}
	}
	var out operatorInputState
	for _, m := range msgs {
		if strings.TrimSpace(m.IOAMessageID) == "" || strings.TrimSpace(m.Text) == "" {
			continue
		}
		if nativeMessageIsNotice(m) {
			out.Notices++
		} else {
			out.Messages++
		}
	}
	return out
}

const closedRoundSection = `
## 已收口项目的补测轮
当前任务目标都已达成，完成收据保持不变。本轮之所以开轮，是因为队列里有操作员/执行者消息：按这些消息和当前有效指令处理，产出照常写成事实（结论仍需证据，候选仍按复核规则处理）。不要创建、改写目标，也不要把本轮工作说成新的目标达成；如果消息要求的工作已经超出这些目标的范围，先说明并请操作员修改任务文档。处理完就结束本轮：没有待办时项目回到空闲，不会自动再开轮，也不会自动暂停。
`

const closedRoundInputUnreadableSection = `
## 已收口项目的补测轮（消息读取失败）
当前任务目标都已达成，完成收据保持不变。本轮无法读取 IOA 消息队列（读取失败，原因见运行记录），因此不能确认是否有操作员/执行者留言。不要据此声称收到或没收到消息，也不要创建、改写目标；按现有输入处理，没有可做的事就结束本轮。
`

const closedRoundHeldSection = `
## 已收口项目的补测轮（消息未列出）
当前任务目标都已达成，完成收据保持不变。队列里还有未列出的操作员/执行者消息：本次输入受条数或字节上限限制，没有带上正文。不要按没有看到的正文推断或声称已读；正文仍在 IOA，按后续运行或通信页查看。不要创建、改写目标，没有可做的事就结束本轮。
`

func closedRoundPrefix(closed bool, state operatorInputState, injection inboxInjection) string {
	if !closed {
		return ""
	}
	switch {
	case injection.ConversationShown:
		return closedRoundSection
	case state.Unreadable() || injection.ReadFailed:
		return closedRoundInputUnreadableSection
	case state.Queued():
		return closedRoundHeldSection
	}
	return ""
}

func (s *Server) continueWork() bool {
	if s == nil {
		return true
	}
	return s.projectFactsLocked().continuable()
}
