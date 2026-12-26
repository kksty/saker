package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/completion"
	"github.com/kksty/saker/internal/model"
)

const (
	actionPause  = "pause"
	actionResume = "resume"
)

const (
	reasonOK                  = "ok"
	reasonRestartRecovery     = "restart_recovery_failed"
	reasonAlreadyPaused       = "already_paused"
	reasonAlreadyRunning      = "already_running"
	reasonCloseoutInProgress  = "closeout_in_progress"
	reasonDeleting            = "deleting"
	reasonNoLedger            = "no_ledger"
	reasonPausedManual        = "paused_manual"
	reasonPausedCompletion    = "paused_completion"
	reasonPausedCommander     = "paused_commander"
	reasonPausedRestart       = "paused_restart"
	reasonPausedNotStarted    = "paused_not_started"
	reasonPausedUnrecorded    = "paused_unrecorded"
	reasonProviderFaultResume = "provider_fault_recovery"
	reasonGoalMetPendingWork  = "goal_met_pending_work"
	reasonGoalMetNothingToDo  = "goal_met_no_work"
	reasonWaitingOperator     = "waiting_operator"
)

type ProjectAction struct {
	ID         string `json:"id"`
	Enabled    bool   `json:"enabled"`
	ReasonCode string `json:"reason_code"`
	Reason     string `json:"reason"`
}

type ProjectFacts struct {
	HasLedger       bool `json:"has_ledger"`
	GoalsTotal      int  `json:"goals_total"`
	GoalsMet        int  `json:"goals_met"`
	GoalsOpen       int  `json:"goals_open"`
	GoalsClosed     int  `json:"goals_closed,omitempty"`
	GoalsActive     int  `json:"goals_active"`
	GoalsStale      int  `json:"goals_stale_receipt,omitempty"`
	Pending         int  `json:"pending_directions"`
	Stopped         int  `json:"stopped_directions,omitempty"`
	Parked          int  `json:"parked_directions,omitempty"`
	Running         int  `json:"running_directions,omitempty"`
	Unread          int  `json:"unread_messages,omitempty"`
	UnreadUnknown   bool `json:"unread_messages_unknown,omitempty"`
	CompletionReady bool `json:"completion_ready,omitempty"`
	CompletionIdle  bool `json:"completion_idle,omitempty"`
	Closeout        bool `json:"closeout,omitempty"`
	Deleting        bool `json:"deleting,omitempty"`
}

type ProjectNote struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

type ProjectActions struct {
	State   projectState    `json:"state"`
	Facts   ProjectFacts    `json:"facts"`
	Actions []ProjectAction `json:"actions"`
	Notes   []ProjectNote   `json:"notes,omitempty"`
}

func (s *Server) projectActions() ProjectActions {
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	return s.projectActionsLocked()
}

func (s *Server) projectActionsLocked() ProjectActions {
	st := s.projectStateLocked()
	facts := s.projectFactsLocked()
	notes := projectNotes(st, facts)
	if !st.Paused {
		if note := s.waitingOperatorNote(); note != nil {
			notes = append(notes, *note)
		}
	}
	return ProjectActions{
		State:   st,
		Facts:   facts,
		Actions: []ProjectAction{s.pauseActionLocked(st, facts), s.resumeActionLocked(st, facts)},
		Notes:   notes,
	}
}

func (s *Server) waitingOperatorNote() *ProjectNote {
	wait := s.Decider.OperatorWait()
	if wait == nil {
		return nil
	}
	return &ProjectNote{
		Code: reasonWaitingOperator,
		Text: "目标未达成、没有在办意图：等操作员处理请求 " + strings.Join(wait.Requests, "、") +
			"（已等待 " + waitedText(time.Since(wait.Since)) + "）",
	}
}

func waitedText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	minutes := int(d / time.Minute)
	if hours := minutes / 60; hours > 0 {
		return strconv.Itoa(hours) + " 小时 " + strconv.Itoa(minutes%60) + " 分"
	}
	return strconv.Itoa(minutes) + " 分钟"
}

func (s *Server) pauseActionLocked(st projectState, facts ProjectFacts) ProjectAction {
	if facts.Deleting {
		return ProjectAction{ID: actionPause, Enabled: false, ReasonCode: reasonDeleting, Reason: "项目正在删除，不能暂停"}
	}
	if st.Paused {
		return ProjectAction{ID: actionPause, Enabled: false, ReasonCode: reasonAlreadyPaused, Reason: "项目已暂停"}
	}
	return ProjectAction{ID: actionPause, Enabled: true, ReasonCode: reasonOK, Reason: "暂停项目：停止指挥官轮次并取消在跑运行（意图回到待派）"}
}

func (s *Server) resumeActionLocked(st projectState, facts ProjectFacts) ProjectAction {
	switch {
	case facts.Deleting:
		return ProjectAction{ID: actionResume, Enabled: false, ReasonCode: reasonDeleting, Reason: "项目正在删除"}
	case facts.Closeout:
		return ProjectAction{ID: actionResume, Enabled: false, ReasonCode: reasonCloseoutInProgress, Reason: "指挥官正在收口：等本轮结束，或先暂停取消"}
	case st.RecoveryError != "":
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonRestartRecovery, Reason: "重新执行启动对账：" + st.RecoveryError}
	case !st.Paused:
		return ProjectAction{ID: actionResume, Enabled: false, ReasonCode: reasonAlreadyRunning, Reason: "项目没有暂停"}
	case st.Kind == pauseKindProviderFault:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonProviderFaultResume, Reason: "模型或凭据故障暂停：修好配置后继续即恢复"}
	}
	switch st.Kind {
	case pauseKindCompletionStandby:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedCompletion, Reason: "旧完成待命：继续会解除暂停并恢复正常调度"}
	case pauseKindCommanderStandby:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedCommander, Reason: "指挥官请求停止：只有操作员能继续"}
	case pauseKindRestart:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedRestart, Reason: "控制面重启后自动恢复未完成：确认现场后继续"}
	case pauseKindNotStarted:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedNotStarted, Reason: "新建项目尚未开始：继续会让指挥官跑第一轮"}
	case pauseKindUnrecorded:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedUnrecorded, Reason: "暂停原因未记录：继续会重新派发待办意图"}
	default:
		return ProjectAction{ID: actionResume, Enabled: true, ReasonCode: reasonPausedManual, Reason: "人工暂停：继续会解除暂停并恢复调度"}
	}
}

func projectNotes(st projectState, f ProjectFacts) []ProjectNote {
	var notes []ProjectNote
	if st.RecoveryError != "" {
		notes = append(notes, ProjectNote{Code: reasonRestartRecovery, Text: st.RecoveryError})
	}
	closed := f.HasLedger && f.GoalsActive > 0 && f.GoalsOpen == 0 && f.GoalsStale == 0
	switch {
	case closed && (f.Pending > 0 || f.Parked > 0 || f.Unread > 0 || f.UnreadUnknown):
		var parts []string
		if f.Pending > 0 {
			parts = append(parts, strconv.Itoa(f.Pending)+" 个待办意图")
		}
		if f.Parked > 0 {
			parts = append(parts, strconv.Itoa(f.Parked)+" 个已停放意图（可显式重开）")
		}
		if f.Unread > 0 {
			parts = append(parts, strconv.Itoa(f.Unread)+" 条未读消息")
		}
		if f.UnreadUnknown {
			parts = append(parts, "消息队列读取失败（无法核实是否还有未读消息）")
		}
		notes = append(notes, ProjectNote{
			Code: reasonGoalMetPendingWork,
			Text: "目标已全部达成，但仍有 " + strings.Join(parts, "、") + "：项目会处理它们，不会改写已完成的目标",
		})
	case closed:
		notes = append(notes, ProjectNote{
			Code: reasonGoalMetNothingToDo,
			Text: "目标已全部达成，且没有待办意图或未读消息（已完成，空闲；给指挥官发消息可补测，不会自动开轮）",
		})
	}
	if st.Paused && st.Kind == pauseKindProviderFault {
		notes = append(notes, ProjectNote{Code: pauseKindProviderFault, Text: "项目因模型或凭据故障暂停：先修好配置再继续"})
	}
	if f.Closeout {
		notes = append(notes, ProjectNote{Code: reasonCloseoutInProgress, Text: "指挥官正在收口：本轮结束后才会接受新的派发"})
	}
	return notes
}

func (f ProjectFacts) continuable() bool {
	if !f.HasLedger || f.GoalsTotal == 0 {
		return true
	}
	if f.GoalsActive == 0 {
		return true
	}
	if f.GoalsOpen > 0 || f.GoalsStale > 0 {
		return true
	}
	if f.UnreadUnknown {
		return true
	}
	return f.Pending > 0 || f.Parked > 0 || f.Unread > 0
}

func (f ProjectFacts) completionReady() bool {
	return f.CompletionReady
}

func (f ProjectFacts) completionIdle() bool {
	return f.CompletionIdle
}

func (s *Server) projectFactsLocked() ProjectFacts {
	f := ProjectFacts{HasLedger: s.Store != nil, Closeout: s.closeout.Load(), Deleting: s.deleting.Load()}
	if s.Store == nil {
		return f
	}
	goals := s.Store.Goals()
	for _, g := range goals {
		f.GoalsTotal++
		if g.Closed {
			f.GoalsClosed++
			continue
		}
		f.GoalsActive++
		switch {
		case g.Met && !g.ReceiptStale:
			f.GoalsMet++
		case g.Met && g.ReceiptStale:
			f.GoalsStale++
			f.GoalsOpen++
		default:
			f.GoalsOpen++
		}
	}
	intents := s.Store.ListIntents()
	for _, in := range intents {
		switch in.Status {
		case model.StatusRunning:
			f.Running++
			f.Pending++
		case model.StatusWaiting:
			f.Pending++
		case model.StatusParked:
			f.Parked++
		case model.StatusPending:
			if in.StoppedBy != "" {
				f.Stopped++
			} else {
				f.Pending++
			}
		}
	}
	if s.NativeInbox != nil {
		state := s.operatorInputState()
		f.Unread = state.Messages
		f.UnreadUnknown = state.Err != nil
	}
	f.CompletionReady = !f.Closeout && !f.Deleting && completion.WorkFinished(goals, intents)
	f.CompletionIdle = f.CompletionReady && f.Unread == 0 && !f.UnreadUnknown
	return f
}
