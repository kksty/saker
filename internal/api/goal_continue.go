package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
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
所有终点目标都已达成，完成收据保持不变。本轮之所以开轮，是因为队列里有操作员/执行者消息：按这些消息和当前有效指令处理，产出照常写成事实（结论仍需证据，候选仍按复核规则处理）。不要创建、改写或追加目标，也不要把本轮工作说成新的目标达成；如果消息要求的工作已经超出这些目标的范围，先说明并请操作员追加目标。处理完就结束本轮：没有待办时项目会再次自动暂停。
`

const closedRoundInputUnreadableSection = `
## 已收口项目的补测轮（消息读取失败）
所有终点目标都已达成，完成收据保持不变。本轮无法读取 IOA 消息队列（读取失败，原因见运行记录），因此不能确认是否有操作员/执行者留言。不要据此声称收到或没收到消息，也不要创建、改写或追加目标；按现有输入处理，没有可做的事就结束本轮。
`

const closedRoundHeldSection = `
## 已收口项目的补测轮（消息未列出）
所有终点目标都已达成，完成收据保持不变。队列里还有未列出的操作员/执行者消息：本次输入受条数或字节上限限制，没有带上正文。不要按没有看到的正文推断或声称已读；正文仍在 IOA，按后续运行或通信页查看。不要创建、改写或追加目标，没有可做的事就结束本轮。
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

func (s *Server) appendGoalAndContinue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Statement        string `json:"statement"`
		Start            string `json:"start"`
		QuantifiedTarget string `json:"quantified_target"`
		IdempotencyKey   string `json:"idempotency_key"`
		Note             string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json: " + err.Error(), "code": "goal_invalid"})
		return
	}
	req.Statement = strings.TrimSpace(req.Statement)
	req.Start = strings.TrimSpace(req.Start)
	req.QuantifiedTarget = strings.TrimSpace(req.QuantifiedTarget)
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	req.Note = strings.TrimSpace(req.Note)
	switch {
	case req.Statement == "":
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "statement 不能为空：目标要能判断真假", "code": "goal_invalid"})
		return
	case req.IdempotencyKey == "":
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "idempotency_key 必填：响应丢失或恢复失败后要用同一个 key 重试，不能重复追加目标",
			"code":  "goal_invalid"})
		return
	case s.Store == nil:
		writeErr(w, http.StatusServiceUnavailable, "这个项目没有账本，不能追加目标")
		return
	}

	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	if s.closeout.Load() {
		writeErr(w, http.StatusConflict, "指挥官正在收口，请等待本轮结束或先暂停取消")
		return
	}

	before := s.projectStateLocked()
	if before.Kind == pauseKindProviderFault {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":             "项目因模型/凭据故障而暂停：先修复外部模型网关，再用同一个 idempotency_key 重试",
			"code":              "project_fault_paused",
			"pause_kind":        before.Kind,
			"pause_kind_before": before.Kind,
			"pause_reason":      before.Reason,
			"created":           false,
			"resumed":           false,
			"needs_human":       true,
		})
		return
	}

	taskText := store.TaskTextForGoal(model.Goal{Statement: req.Statement, Start: req.Start})
	goal, created, err := s.Store.AddGoalIdempotent(model.Goal{
		Statement:        taskText,
		Start:            "",
		QuantifiedTarget: req.QuantifiedTarget,
		IdempotencyKey:   req.IdempotencyKey,
		UpdatedBy:        documentAuthor(r),
	})
	if err != nil {
		if errors.Is(err, store.ErrGoalIdempotencyConflict) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "goal_idempotency_conflict"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "追加目标失败：" + err.Error(), "code": "goal_append_failed"})
		return
	}
	if created {
		text := goal.Statement
		if req.Note != "" {
			text += "（" + req.Note + "）"
		}
		s.recordAction("goal", goal.ID, text)
	}
	if _, _, err := s.Store.SyncTaskDocumentToCurrentGoal(documentAuthor(r)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "目标已追加，但同步任务文档失败：" + err.Error(), "code": "task_sync_failed", "retryable": true})
		return
	}

	current := s.projectStateLocked()
	if current.Paused && current.Kind == pauseKindProviderFault {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":             "目标已追加，但项目在请求期间因模型/凭据故障暂停：未恢复项目；修复后用同一个 idempotency_key 重试会找回该目标并继续",
			"code":              "project_fault_paused",
			"goal":              goal,
			"created":           created,
			"resumed":           false,
			"retryable":         true,
			"pause_kind_before": before.Kind,
			"pause_kind_after":  current.Kind,
			"pause_reason":      current.Reason,
		})
		return
	}

	resumedFrom := ""
	if current.Paused {
		switch current.Kind {
		case pauseKindNotStarted, pauseKindCompletionStandby, pauseKindManualPause, pauseKindCommanderStandby, pauseKindRestart:
			resumedFrom = current.Kind
		}
	}
	resumed := false
	if resumedFrom != "" {
		if err := s.setProjectPaused(false); err != nil {
			after := s.projectStateLocked()
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":             "目标已追加，但无法保存继续状态，项目保持暂停；用同一个 idempotency_key 重试会找回该目标并完成恢复：" + err.Error(),
				"code":              "resume_failed",
				"goal":              goal,
				"created":           created,
				"resumed":           false,
				"retryable":         true,
				"pause_kind_before": before.Kind,
				"pause_kind_after":  after.Kind,
				"pause_reason":      after.Reason,
			})
			return
		}
		s.resumeProjectRuntimeLocked()
		resumed = true
		go s.pump()
	}

	woken := false
	if (created || resumed) && s.Decider != nil && !s.Decider.Paused() && !s.paused.Load() {
		s.Decider.Wake("operator")
		woken = true
	}

	after := s.projectStateLocked()
	note := ""
	switch {
	case resumed && resumedFrom == pauseKindCompletionStandby:
		note = "项目此前处于完成待命，已追加目标并显式恢复派发；旧目标的完成收据保持不变。"
	case resumed && resumedFrom == pauseKindCommanderStandby:
		note = "项目此前由指挥官请求停止，已按本次显式操作追加目标并恢复派发；指挥官请求停止的原因仍在它的暂停说明里。"
	case resumed && resumedFrom == pauseKindRestart:
		note = "项目此前因控制面重启而暂停、自动恢复未完成，已按本次显式操作追加目标并恢复派发；旧目标的完成收据保持不变。"
	case resumed && resumedFrom == pauseKindNotStarted:
		note = "项目此前尚未开始，已按本次显式操作追加目标并开始；旧目标的完成收据保持不变。"
	case resumed:
		note = "项目此前是人工暂停，已按本次显式操作恢复；旧目标的完成收据保持不变。"
	case !created:
		note = "这个 idempotency_key 已创建过该目标：没有重复追加。"
	case after.Paused && after.Kind == pauseKindUnrecorded:
		note = "暂停原因未记录：目标已追加，但项目仍保持暂停；确认现场后点「继续项目」再派发。"
	case before.Kind == pauseKindWaitingHuman:
		note = "项目未暂停（有意图在等待人工）：只追加了目标，没有改动运行/等待状态。"
	case before.Kind == pauseKindWaitingOther, before.Kind == pauseKindWaitingAction:
		note = "目标已追加；现有外部结果等待继续保留，无需为此人工确认。"
	default:
		note = "项目在运行中：只追加了目标，没有改动在跑意图。"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"goal":              goal,
		"created":           created,
		"resumed":           resumed,
		"resumed_from":      resumedFrom,
		"decider_woken":     woken,
		"decider_paused":    s.Decider != nil && s.Decider.Paused(),
		"paused_before":     before.Paused,
		"pause_kind_before": before.Kind,
		"paused_after":      after.Paused,
		"pause_kind_after":  after.Kind,
		"pause_reason":      after.Reason,
		"retryable":         false,
		"note":              note,
	})
}
