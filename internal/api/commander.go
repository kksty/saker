package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type recentAction struct {
	Seq    uint64
	Kind   string
	ID     string
	Text   string
	RunID  string
	Scoped bool
}

func (s *Server) recordAction(kind, id, text string) {
	s.recordActionScoped("", false, kind, id, text)
}

func (s *Server) recordActionFor(runID, kind, id, text string) {
	s.recordActionScoped(runID, true, kind, id, text)
}

func (s *Server) recordActionScoped(runID string, scoped bool, kind, id, text string) {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > 120 {
		text = string(r[:120]) + "…"
	}
	s.recentMu.Lock()
	s.recentSeq++
	s.recent = append(s.recent, recentAction{
		Seq: s.recentSeq, Kind: kind, ID: id, Text: text, RunID: runID, Scoped: scoped,
	})
	if len(s.recent) > 200 {
		s.recent = s.recent[len(s.recent)-200:]
	}
	s.recentMu.Unlock()
}

func (s *Server) ActionMark() uint64 {
	s.recentMu.Lock()
	defer s.recentMu.Unlock()
	return s.recentSeq
}

func (s *Server) ActionsSince(mark uint64, runID ...string) []decider.Action {
	s.recentMu.Lock()
	defer s.recentMu.Unlock()
	roundID := ""
	if len(runID) > 0 {
		roundID = runID[0]
	}
	out := make([]decider.Action, 0, 4)
	kept := s.recent[:0]
	for _, a := range s.recent {
		if a.Seq <= mark {
			kept = append(kept, a)
			continue
		}
		if a.Scoped && roundID != "" && a.RunID != roundID {
			continue
		}
		out = append(out, decider.Action{Kind: a.Kind, ID: a.ID, Text: a.Text})
	}
	s.recent = kept
	return out
}

func (s *Server) CommanderDir() string {
	return filepath.Join(filepath.Dir(s.CaseRoot), "commander")
}

func (s *Server) apiBase() string {
	if base := strings.TrimSpace(s.APIBase); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "http://127.0.0.1:8080"
}

func (s *Server) noteStateAPI() string {
	if s.Project == nil {
		return ""
	}
	return s.apiBase() + "/p/" + s.Project.ID + "/api/state"
}

func (s *Server) CommanderHeader() string {
	id := ""
	if s.Project != nil {
		id = s.Project.ID
	}
	base := s.apiBase()
	return fmt.Sprintf("- 项目：`%s`\n- 控制面：`%s`\n- 令牌与地址已在每个命令里就绪：`$SAKER_AUTH`（一行 `Authorization: Bearer …`）、`$SAKER_BATTLE`（战场与笔记基址）、`$SAKER_AGENT`（参与者基址）、`$SAKER_API`（控制面地址）、`$SAKER_PROJECT`、`$SAKER_BIN`（saker 可执行文件绝对路径）；直接用。为空时用 `$(cat .saker/auth)` 与 `.saker/identity.json` 兜底\n- 读状态优先用原生只读工具（`saker_board`、`saker_wake`、`saker_facts`、`saker_playbooks`、`saker_kb` 等；参数、分页与输出格式见工具说明）；不可用时用 `\"$SAKER_BIN\"` 的 board/wake/facts/playbooks/kb 读命令或 `$SAKER_BATTLE` 原始接口兜底；写操作仍用 API/curl\n- 当前时间可用原生只读工具 `saker_time` 按需查询（Saker 服务端同一时钟；不要求每轮调用）\n- 接口手册：`%s`（按需读取；角色契约以本轮 skill 与输入为准）\n- 原始接口兜底：读 `$SAKER_BATTLE/board`，请求头用 `$SAKER_AUTH`；笔记是 `$SAKER_BATTLE/state`\n- 署名：控制面按令牌归属，写操作不必自己加署名头\n- 会话目录：`%s`",
		id, base, filepath.Join(s.SkillsDir, "commander", "reference.md"), s.CommanderDir())
}

func (s *Server) consumeRestarted() bool {
	return s.Lifecycle.TakeRestarted()
}

func (s *Server) CommanderRoundContext() decider.RoundContext {
	rc := decider.RoundContext{Restarted: s.consumeRestarted()}
	if api := s.noteStateAPI(); api != "" && s.Collab != nil && strings.TrimSpace(s.CaseRoot) != "" {
		rc.StateAPI = api
		rc.StateToken = authPath(s.CommanderDir())
	}
	if s.Exec == nil {
		return rc
	}
	node := executor.ResolveNode(s.Exec, "")
	if previous, ok := s.latestSessionRun(s.CommanderDir()); ok {
		s.ensureSessionFile(previous, s.CommanderDir())
	}
	rc.Resume = executor.CanResume(s.Exec, node, s.CommanderDir())
	return rc
}

func (s *Server) failCommanderRun(runID, reason string) {
	now := time.Now()
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.EndedAt = &now
		r.ExitReason = reason
	})
	if j := s.journal(runID); j != nil {
		if err := j.append(map[string]any{"kind": "commander_failed", "at": now, "reason": s.redactSecrets(reason)}); err != nil {
			if !errors.Is(err, errNoJournal) {
				log.Printf("run %s：写 commander_failed 事件失败：%v", runID, err)
			}
		}
	}
}

func (s *Server) commanderIdentity(runID string, resume bool) (collab.Identity, error) {
	s.commanderMu.Lock()
	defer s.commanderMu.Unlock()
	if resume && s.commanderIdent != nil {
		if _, ok := s.Collab.Resolve(s.commanderIdent.Token); ok {
			if s.Collab.Adopt(s.commanderIdent.Token, runID, s.commanderIdent.Generation) {
				s.commanderIdent.RunID = runID
				return *s.commanderIdent, nil
			}
		}
	}
	if s.commanderIdent != nil {
		s.Collab.RevokeRun(s.commanderIdent.RunID)
		s.commanderIdent = nil
	}
	ident, err := s.Collab.Issue(collab.Identity{
		ProjectID: s.Project.ID, ParticipantID: collab.CommanderID,
		RunID: runID, APIBase: s.apiBase(),
	})
	if err != nil {
		return collab.Identity{}, err
	}
	s.commanderIdent = &ident
	return ident, nil
}

func (s *Server) RevokeCommanderIdentity() {
	s.commanderMu.Lock()
	defer s.commanderMu.Unlock()
	if s.Collab != nil && s.commanderIdent != nil {
		s.Collab.RevokeRun(s.commanderIdent.RunID)
	}
	s.commanderIdent = nil
}

func (s *Server) CheckCommanderHost() error { return s.CheckLocalHost() }
func (s *Server) CommanderModelInfo() (string, int) {
	if s.ModelSettings != nil {
		_, name, window := s.ModelSettings()
		return name, window
	}
	return "", s.ModelContext()
}

func (s *Server) commanderSkillFellOutOfSession() bool {
	runs := s.Store.Runs()
	last := -1
	for i, r := range runs {
		if r.Purpose == "commander" {
			last = i
		}
	}
	return last >= 0 && runs[last].Compacted
}

func (s *Server) StartCommander(ctx context.Context, prompt string, resume bool) (executor.Result, []decider.Action, error) {
	roundCtx := ctx
	if ctx.Err() != nil {
		return executor.Result{}, nil, context.Cause(ctx)
	}
	if s.Exec == nil {
		return executor.Result{}, nil, fmt.Errorf("指挥官没有可用的执行器")
	}
	if s.deleting.Load() || s.closing.Load() || (s.paused.Load() || s.Decider != nil && s.Decider.Paused()) && !(s.closeout.Load() && decider.CloseoutRound(ctx)) {
		return executor.Result{}, nil, fmt.Errorf("项目已暂停或正在删除")
	}
	node := executor.ResolveNode(s.Exec, "")
	if node == s.LocalNode {
		if err := s.CheckLocalHost(); err != nil {
			return executor.Result{}, nil, err
		}
	}
	workDir := s.CommanderDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".saker"), 0o755); err != nil {
		return executor.Result{}, nil, err
	}
	if previous, ok := s.latestSessionRun(workDir); ok {
		s.ensureSessionFile(previous, workDir)
	}
	if resume && !executor.CanResume(s.Exec, node, workDir) {
		resume = false
	}
	if !resume || s.commanderSkillFellOutOfSession() {
		prompt = "/skill:commander " + s.CommanderHeader() + "\n\n" + prompt
	}

	run := model.Run{Node: node, Purpose: "commander", ContextWindow: s.ModelContext()}
	input := decider.CommanderRoundInput(ctx)
	run.CommanderRound, run.NoteRead = input.Round, input.Note
	if input.Handoff != nil {
		cycle := *input.Handoff
		run.HandoffCycle = &cycle
		run.HandoffDone = cycle.Done
	}
	if s.ModelSettings != nil {
		run.Provider, run.Model, run.ContextWindow = s.ModelSettings()
		run.ConfiguredModel = run.Model
	}

	run, err := s.Store.AddRun(run)
	if err != nil {
		return executor.Result{}, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settleRun := s.TrackPurposeRun
	if s.closeout.Load() && decider.CloseoutRound(ctx) {
		settleRun = s.Lifecycle.TrackCloseoutRun
	}
	settle := settleRun(run.ID, cancel)
	if s.Timeout > 0 {
		var tcancel context.CancelFunc
		ctx, tcancel = context.WithTimeout(ctx, s.Timeout)
		defer tcancel()
	}

	if s.Collab != nil && s.Project != nil && strings.TrimSpace(s.CaseRoot) != "" {
		ident, ierr := s.commanderIdentity(run.ID, resume)
		if ierr == nil {
			ierr = writeRunIdentity(workDir, ident)
		}
		if ierr != nil {
			settle()
			s.failCommanderRun(run.ID, "指挥官笔记身份："+ierr.Error())
			return executor.Result{}, nil, ierr
		}
	}

	logDir := filepath.Join(s.DataDir, "runs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		settle()
		s.failCommanderRun(run.ID, "准备指挥官日志目录失败："+err.Error())
		return executor.Result{}, nil, err
	}
	logPath := filepath.Join(logDir, run.ID+".jsonl")
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		settle()
		s.failCommanderRun(run.ID, "打开指挥官日志失败："+err.Error())
		return executor.Result{}, nil, err
	}
	var observed executor.Result
	defer func() {
		s.closeJournal(run.ID)
		if len(observed.Children) > 0 {
			s.startObservation(run.ID, observed)
		}
	}()
	s.noteRunStarted(run.ID, run.IntentID, "commander", workDir)

	started := time.Now()
	var instructionErr error
	if deliveryID := decider.CommanderDeliveryID(ctx); deliveryID != "" {
		instructionErr = s.Store.BindCommanderDeliveryRun(deliveryID, run.ID)
	}
	var instructions []model.Instruction
	if instructionErr == nil {
		instructions, instructionErr = s.Store.PrepareCommanderInstructions(run.ID)
	}
	if instructionErr != nil {
		settle()
		now := time.Now()
		_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = model.RunFailed
			r.EndedAt = &now
			r.ExitReason = "准备指挥官输入失败：" + instructionErr.Error()
		})
		return executor.Result{}, nil, instructionErr
	}
	if sc := s.consumeResumeScope(); sc != nil {
		scopeSection := fmt.Sprintf(
			"## 本轮继续的目标\n操作员点了「继续当前目标」：%s（%s）。按当前 board、state 与 instructions 继续。\n\n",
			sc.Statement, sc.GoalID)
		if next, injErr := insertBeforePromptSection(prompt, scopeSection, promptBoardAnchor); injErr != nil {
			settle()
			s.failCommanderRun(run.ID, "指挥官轮布局：prompt_anchor_missing: "+injErr.Error())
			return executor.Result{}, nil, fmt.Errorf("prompt_anchor_missing: %w", injErr)
		} else {
			prompt = next
		}
		s.NoteInjected(run.ID, "resume_goal", sc.GoalID, len(scopeSection), "resume_goal")
	}
	section := instructionSection(instructions, run.ID)
	if next, injErr := insertBeforePromptSection(prompt, section, promptBoardAnchor); injErr != nil {
		settle()
		s.failCommanderRun(run.ID, "指挥官轮布局：prompt_anchor_missing: "+injErr.Error())
		return executor.Result{}, nil, fmt.Errorf("prompt_anchor_missing: %w", injErr)
	} else {
		prompt = next
	}
	s.NoteInjected(run.ID, "instruction", "", len(section), "instructions")
	if detail, ids := s.operatorRequestDetailSection(); detail != "" {
		if next, injErr := insertBeforePromptSection(prompt, detail, promptBoardAnchor); injErr != nil {
			settle()
			s.failCommanderRun(run.ID, "指挥官轮布局：prompt_anchor_missing: "+injErr.Error())
			return executor.Result{}, nil, fmt.Errorf("prompt_anchor_missing: %w", injErr)
		} else {
			prompt = next
		}
		s.NoteInjected(run.ID, "operator_request", "", len(detail), "operator_request")
		if err := s.Store.ClearOperatorDetailRequests(ids); err != nil {
			log.Printf("commander run %s: 清除操作员请求明细标记失败：%v", run.ID, err)
		}
	}
	closed := s.goalsClosed()
	inbox := s.startupInboxDetailed(collab.CommanderID, run.ID)
	inputState := operatorInputState{}
	if closed && !inbox.ConversationShown && !inbox.ReadFailed {
		inputState = s.operatorInputState()
	}
	prompt += closedRoundPrefix(closed, inputState, inbox) + inbox.Text
	mark := s.ActionMark()
	if n := decider.StateInjectionBytes(prompt); n > 0 {
		ref := ""
		if run.NoteRead != nil {
			ref = fmt.Sprintf("notebook:commander@%d#%s", run.NoteRead.Version, run.NoteRead.SHA256)
		}
		s.NoteInjected(run.ID, "state", ref, n, "state")
	}
	if n := decider.UntrustedInputBytes(prompt); n > 0 {
		s.NoteInjected(run.ID, "boundary", "", n, "untrusted_input_commander")
	}
	modelRecorded := false
	stall := s.newRunStallDetector()
	var inboxCommitted atomic.Bool
	observeChild, clearLiveChildren := s.liveChildObserver(run.ID)
	defer clearLiveChildren()
	res, runErr := executor.Result{}, ctx.Err()
	if runErr == nil {
		s.appendEventLogged(run.ID, "input", map[string]any{"kind": "input", "at": time.Now(), "text": prompt, "prompt_section": "commander_round"})
		boundSession := ""
		if resume {
			if info, ok := aopexec.ReadSession(workDir); ok {
				boundSession = info.Session
			}
		}
		_ = aopexec.BindSessionForStart(workDir, run.ID, boundSession)
		res, runErr = s.Exec.Run(ctx, executor.Request{
			Prompt:  prompt,
			WorkDir: workDir,
			Node:    node,
			Purpose: "commander",
			Resume:  resume,
		}, func(ev executor.Event) {
			if inboxDeliveryObserved(ev) && !inboxCommitted.Swap(true) {
				s.commitInbox(inbox)
			}
			s.markNativeSubagentObservation(run.ID, &ev)
			if err := s.appendRunEvent(run.ID, ev); err != nil {
				log.Printf("commander run %s: 写事件失败：%v", run.ID, err)
			}
			s.noteSessionActivity(run.ID, ev)
			if strings.TrimSpace(ev.ParentSessionID) != "" {
				observeChild(ev)
				s.Store.TouchRunEvent(run.ID, time.Now())
				return
			}
			if ev.Kind == executor.KindSession && strings.TrimSpace(ev.SessionID) != "" {
				_ = aopexec.BindSession(workDir, run.ID, strings.TrimSpace(ev.SessionID))
			}
			if ev.Compact != nil || executor.IsCompactionState(ev.State) {
				s.noteRunSessionHealth(run.ID, ev)
			}
			s.noteNativeSubagentUsage(run.ID, ev)
			if !modelRecorded && ev.Kind == executor.KindSession && strings.TrimSpace(ev.Text) != "" {
				modelRecorded = true
				_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) {
					r.Model = strings.TrimSpace(ev.Text)
					r.SessionModel = r.Model
				})
			}
			s.noteRunEvent(run.ID, time.Now(), ev.Kind, ev.Tool, ev.Text)
			if ev.ContextTokens > 0 {
				s.Store.ProgressRun(run.ID, ev.ContextTokens)
			}
			if ev.ContextWindow > 0 {
				s.Store.ProgressWindow(run.ID, ev.ContextWindow)
			}
			if stall.observe(ev) {
				s.noteModelStall(run.ID)
			}
		})
	}

	observed = res
	if !inboxCommitted.Swap(true) && res.UsageRequests > 0 {
		s.commitInbox(inbox)
	}
	s.persistSessionPointer(run.ID, workDir)
	res.LedgerRunID = run.ID
	now := time.Now()
	status, reason := model.RunDone, ""
	canceledCause := ""
	if cause := settle(); cause != "" {
		status = model.RunCanceled
		canceledCause = cause
		if cause == model.CancelCauseModelStall {
			reason = "指挥官模型连续空回复（model_stall）：本轮已取消，下一轮请换档或检查端点"
		} else {
			reason = "项目停止：指挥官会话被取消（" + cause + "）"
		}
	} else if errors.Is(context.Cause(roundCtx), decider.ErrPaused) {
		status, canceledCause, reason = model.RunCanceled, model.CancelCausePause, "操作员暂停：指挥官本轮已取消"
	} else if cause := context.Cause(roundCtx); errors.Is(cause, decider.ErrRoundTimeout) {
		status = model.RunCanceled
		canceledCause = model.CancelCauseRoundTimeout
		reason = "指挥官" + cause.Error() + "：本轮已截断，下一次唤醒重新决策（会话保留）"
	} else {
		switch {
		case runErr != nil:
			status, reason = model.RunFailed, runErr.Error()
		case res.ExitCode != 0:
			status, reason = model.RunFailed, strings.TrimSpace(res.Output)
		case res.IsError || res.StopReason == "error":
			status, reason = model.RunFailed, "harness 报告这一轮失败（stop_reason="+res.StopReason+"）"
		}
	}
	_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = status
		r.StartedAt = started
		r.EndedAt = &now
		r.Events = res.Events
		r.ExitReason = reason
		r.Tokens = res.Tokens
		r.StopReason = res.StopReason
		if status == model.RunCanceled {
			r.CancelCause = canceledCause
		}
		if res.ContextWindow > 0 {
			r.ContextWindow = res.ContextWindow
		}
		if res.FinalContextTokens > 0 {
			r.FinalContextTokens = res.FinalContextTokens
		}
		r.Compacted = r.Compacted || res.Compacted
		r.CompactionUnknown = r.CompactionUnknown || res.CompactionUnknown || (res.Compacted && r.Compactions == 0)
		r.LastState = res.LastState
		r.LogPath = logPath
		if len(res.Children) > 0 {
			child := toModelChildUsage(res.ChildUsage)
			r.ChildUsage = &child
		}
		r.Usage = model.Usage{
			InputTokens: res.InputTokens, OutputTokens: res.OutputTokens,
			CachedInputTokens: res.CachedInputTokens, CacheWriteTokens: res.CacheWriteTokens,
			TotalTokens: res.Tokens, Requests: res.UsageRequests, Missing: res.UsageMissing,
			Known: res.UsageKnown,
		}
	})
	s.recordChildPeaks(run.ID)
	s.flushRunWarnings(run.ID)
	if status == model.RunFailed {
		if class := s.providerFailureClass(run.ID, res); class.requiresOperator() {
			s.addProviderWarning(run.ID, fmt.Sprintf(
				"指挥官模型凭据不可用（%s）：项目已自动暂停，检查外部模型网关后手动继续", class))
			s.pauseForProviderFailure(class, "指挥官轮次失败")
		}
		return res, s.ActionsSince(mark, run.ID), fmt.Errorf("指挥官会话失败：%s", reason)
	}
	if canceledCause == model.CancelCauseModelStall {
		return res, s.ActionsSince(mark, run.ID), fmt.Errorf(
			"%w；会话保留，请检查外部模型网关后继续",
			decider.ErrCommanderStalled)
	}
	if status == model.RunCanceled && canceledCause != model.CancelCauseRoundTimeout {
		return res, s.ActionsSince(mark, run.ID), fmt.Errorf("指挥官运行已取消：%s", canceledCause)
	}
	return res, s.ActionsSince(mark, run.ID), nil
}
