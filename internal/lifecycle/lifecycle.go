package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type Gates struct {
	Closing  *atomic.Bool
	Paused   *atomic.Bool
	Deleting *atomic.Bool
}

type Options struct {
	Store *store.Store
	Gates Gates

	InstanceDispatch func() *sync.Mutex

	ProjectLimit       func() int
	RunningIntentCount func() int
	MaxWorkers         func() int
	GlobalRunning      func() int

	PlanRun  func(in model.Intent, continuedFrom string) (model.Run, string, error)
	Dispatch func(ctx context.Context, in model.Intent, runID, nodeID string, resume bool, prompt string, keepPrompt bool, lead, leadActor, dispatchedBy string)

	RevokeRun            func(runID string)
	RemoveRunIdentity    func(intentID, runID string)
	Redact               func(string) string
	AfterSettle          func(intentID, runID, status string)
	WakeDecider          func(reason string)
	AfterProviderFailure func(runID, intentID, status string, res executor.Result)

	Pump               func()
	PauseDecider       func(reason string)
	BrowserActiveCount func() int
}

type Service struct {
	o Options

	mu            sync.Mutex
	dispatchMu    sync.Mutex
	cancels       map[string]context.CancelCauseFunc
	canceled      map[string]bool
	cancelReasons map[string]string
	cancelCauses  map[string]string
	purposeRuns   map[string]*purposeRun
	reviewRuns    map[string]*purposeRun

	restarted atomic.Bool
}

type purposeRun struct {
	cancel context.CancelFunc
	cause  string
}

func New(o Options) *Service {
	mustOptions(o)
	return &Service{
		o:             o,
		cancels:       map[string]context.CancelCauseFunc{},
		canceled:      map[string]bool{},
		cancelReasons: map[string]string{},
		cancelCauses:  map[string]string{},
		purposeRuns:   map[string]*purposeRun{},
		reviewRuns:    map[string]*purposeRun{},
	}
}

func mustOptions(o Options) {
	missing := func(name string) {
		panic(fmt.Sprintf("lifecycle.New: missing required option %s", name))
	}
	switch {
	case o.Store == nil:
		missing("Store")
	case o.Gates.Closing == nil || o.Gates.Paused == nil || o.Gates.Deleting == nil:
		missing("Gates")
	case o.ProjectLimit == nil:
		missing("ProjectLimit")
	case o.RunningIntentCount == nil:
		missing("RunningIntentCount")
	case o.PlanRun == nil:
		missing("PlanRun")
	case o.Dispatch == nil:
		missing("Dispatch")
	case o.RevokeRun == nil || o.RemoveRunIdentity == nil || o.Redact == nil:
		missing("settlement seams")
	case o.AfterSettle == nil || o.WakeDecider == nil:
		missing("settlement seams")
	}
}

func (s *Service) SetPaused(paused bool) { s.o.Gates.Paused.Store(paused) }

func (s *Service) SetDeleting(deleting bool) { s.o.Gates.Deleting.Store(deleting) }

func (s *Service) Paused() bool { return s.o.Gates.Paused.Load() }

func (s *Service) Deleting() bool { return s.o.Gates.Deleting.Load() }

func (s *Service) Closing() bool { return s.o.Gates.Closing.Load() }

func (s *Service) Restarted() bool { return s.restarted.Load() }

func (s *Service) TakeRestarted() bool { return s.restarted.CompareAndSwap(true, false) }

func (s *Service) CancelRun(runID string) error {
	return s.CancelRunWithCause(runID, model.CancelCauseOperator, "已取消（人工或重派）")
}

func (s *Service) CancelRunWithCause(runID, cause, reason string) error {
	return s.cancelWithCause(runID, cause, reason)
}

func (s *Service) CancelRunWithReason(runID, reason string) error {
	return s.cancelWithCause(runID, model.CancelCauseWatchdog, reason)
}

func (s *Service) cancelWithCause(runID, cause, reason string) error {
	s.mu.Lock()
	if p, ok := s.reviewRuns[runID]; ok {
		p.cause = cause
		s.mu.Unlock()
		p.cancel()
		return nil
	}
	if p, ok := s.purposeRuns[runID]; ok {
		p.cause = cause
		s.mu.Unlock()
		p.cancel()
		return nil
	}
	cancel, ok := s.cancels[runID]
	if ok {
		s.canceled[runID] = true
		s.cancelReasons[runID] = reason
		s.cancelCauses[runID] = cause
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("run %s 不在运行", runID)
	}
	cancel(executor.StoppedCause{Cause: cause, Reason: reason})
	return nil
}

func (s *Service) CancelReason(runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelReasons[runID]
}

func (s *Service) AdoptRun(runID string, cancel context.CancelFunc) func() {
	s.mu.Lock()
	s.cancels[runID] = func(error) { cancel() }
	switch {
	case s.o.Gates.Closing.Load():
		s.canceled[runID] = true
		s.cancelReasons[runID] = "控制面正在关闭：取消接续观察"
		s.cancelCauses[runID] = model.CancelCauseRestart
		cancel()
	case s.o.Gates.Deleting.Load():
		s.canceled[runID] = true
		s.cancelReasons[runID] = "项目正在删除：取消接续观察"
		s.cancelCauses[runID] = model.CancelCauseProjectStop
		cancel()
	}
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.cancels, runID)
			delete(s.canceled, runID)
			delete(s.cancelReasons, runID)
			delete(s.cancelCauses, runID)
			s.mu.Unlock()
		})
	}
}

func (s *Service) CancelCause(runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelCauses[runID]
}

func (s *Service) SetCancelCause(runID, cause string) {
	s.mu.Lock()
	s.cancelCauses[runID] = cause
	s.mu.Unlock()
}

func (s *Service) WasCanceled(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canceled[runID]
}

func (s *Service) RunActive(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancels[runID] != nil || s.purposeRuns[runID] != nil || s.reviewRuns[runID] != nil
}

func (s *Service) BeginDrain() {
	s.o.Gates.Closing.Store(true)
	if s.o.PauseDecider != nil {
		s.o.PauseDecider("控制台正在关闭")
	}
}

func (s *Service) BeginShutdown() int {
	s.BeginDrain()
	return s.CancelAll()
}

func (s *Service) CancelAll() int {
	return s.CancelAllWithCause(model.CancelCauseRestart, "项目停止：取消所有运行")
}

func (s *Service) CancelAllWithCause(cause, reason string) int {
	s.mu.Lock()
	ids := make([]string, 0, len(s.cancels)+len(s.purposeRuns)+len(s.reviewRuns))
	for id := range s.cancels {
		ids = append(ids, id)
	}
	for id := range s.purposeRuns {
		ids = append(ids, id)
	}
	for id := range s.reviewRuns {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		_ = s.cancelWithCause(id, cause, reason)
	}
	return len(ids)
}

func (s *Service) CancelProjectWorkWithCause(cause, reason string) int {
	return s.CancelProjectWorkExcept(cause, reason, "")
}

func (s *Service) CancelProjectWorkExcept(cause, reason, skipRunID string) int {
	s.mu.Lock()
	ids := make([]string, 0, len(s.cancels)+len(s.purposeRuns))
	for id := range s.cancels {
		if id != skipRunID {
			ids = append(ids, id)
		}
	}
	for id := range s.purposeRuns {
		if id != skipRunID {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		_ = s.cancelWithCause(id, cause, reason)
	}
	return len(ids)
}

func (s *Service) TrackPurposeRun(runID string, cancel context.CancelFunc) func() string {
	return s.trackPurposeRun(runID, cancel, false)
}

func (s *Service) TrackCloseoutRun(runID string, cancel context.CancelFunc) func() string {
	return s.trackPurposeRun(runID, cancel, true)
}

func (s *Service) trackPurposeRun(runID string, cancel context.CancelFunc, closeout bool) func() string {
	s.mu.Lock()
	p := &purposeRun{cancel: cancel}
	if s.o.Gates.Closing.Load() {
		p.cause = model.CancelCauseRestart
		cancel()
	} else if s.o.Gates.Deleting.Load() || s.o.Gates.Paused.Load() && !closeout {
		p.cause = model.CancelCausePause
		cancel()
	}
	s.purposeRuns[runID] = p
	s.mu.Unlock()
	return s.untrackRun(s.purposeRuns, runID)
}

func (s *Service) TrackReviewRun(runID string, cancel context.CancelFunc) func() string {
	s.mu.Lock()
	p := &purposeRun{cancel: cancel}
	switch {
	case s.o.Gates.Closing.Load():
		p.cause = model.CancelCauseRestart
		cancel()
	case s.o.Gates.Deleting.Load():
		p.cause = model.CancelCausePause
		cancel()
	}
	s.reviewRuns[runID] = p
	s.mu.Unlock()
	return s.untrackRun(s.reviewRuns, runID)
}

func (s *Service) untrackRun(registry map[string]*purposeRun, runID string) func() string {
	var once sync.Once
	var cause string
	return func() string {
		once.Do(func() {
			s.mu.Lock()
			if p := registry[runID]; p != nil {
				cause = p.cause
			}
			delete(registry, runID)
			s.mu.Unlock()
		})
		return cause
	}
}

func (s *Service) WaitIdle(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		s.mu.Lock()
		n := len(s.cancels) + len(s.purposeRuns) + len(s.reviewRuns)
		s.mu.Unlock()
		if s.o.BrowserActiveCount != nil {
			n += s.o.BrowserActiveCount()
		}
		if n == 0 && !s.hasPurposeRun() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Service) RegistryEmpty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cancels) == 0 && len(s.purposeRuns) == 0 && len(s.reviewRuns) == 0
}

func (s *Service) hasPurposeRun() bool {
	for _, r := range s.o.Store.Runs() {
		if r.Status == model.RunRunning && r.Purpose != "" {
			return true
		}
	}
	return false
}

func (s *Service) HasCapacity() bool {
	limit := s.o.ProjectLimit()
	if limit > 0 && s.o.RunningIntentCount() >= limit {
		return false
	}
	if maxWorkers := s.o.MaxWorkers(); maxWorkers > 0 && s.o.GlobalRunning != nil &&
		s.o.GlobalRunning() >= maxWorkers {
		return false
	}
	return true
}

func (s *Service) ProjectCapacity() (running, limit int) {
	return s.o.RunningIntentCount(), s.o.ProjectLimit()
}

func (s *Service) InstanceCapacity() (running, limit int) {
	limit = s.o.MaxWorkers()
	if s.o.GlobalRunning != nil {
		running = s.o.GlobalRunning()
	}
	return running, limit
}

func (s *Service) Start(id, prompt, continuedFrom string, resume, keepPrompt bool, owner string) (string, error) {
	return s.start(id, prompt, "", "", "", continuedFrom, resume, keepPrompt, owner, "", false)
}

func (s *Service) StartAllowParked(id, prompt, continuedFrom string, resume, keepPrompt bool, owner string) (string, error) {
	return s.start(id, prompt, "", "", "", continuedFrom, resume, keepPrompt, owner, "", true)
}

func (s *Service) StartDispatched(id, prompt, continuedFrom string, resume, keepPrompt bool, owner, dispatchedBy string) (string, error) {
	return s.start(id, prompt, "", "", dispatchedBy, continuedFrom, resume, keepPrompt, owner, "", false)
}

func (s *Service) StartDispatchedAllowParked(id, prompt, continuedFrom string, resume, keepPrompt bool, owner, dispatchedBy string) (string, error) {
	return s.start(id, prompt, "", "", dispatchedBy, continuedFrom, resume, keepPrompt, owner, "", true)
}

func (s *Service) StartWithLead(id, prompt, lead, leadActor, dispatchedBy, continuedFrom string, resume, keepPrompt bool, owner string) (string, error) {
	return s.start(id, prompt, lead, leadActor, dispatchedBy, continuedFrom, resume, keepPrompt, owner, "", false)
}

func (s *Service) StartWithLeadAllowParked(id, prompt, lead, leadActor, dispatchedBy, continuedFrom string, resume, keepPrompt bool, owner string) (string, error) {
	return s.start(id, prompt, lead, leadActor, dispatchedBy, continuedFrom, resume, keepPrompt, owner, "", true)
}

func (s *Service) StartAutoRedispatch(id, prompt, continuedFrom string, resume, keepPrompt bool, previousRun string) (string, error) {
	return s.start(id, prompt, "", "", "", continuedFrom, resume, keepPrompt, "", previousRun, false)
}

func (s *Service) start(id, prompt, lead, leadActor, dispatchedBy, continuedFrom string, resume, keepPrompt bool, owner string, autoRedispatchedFrom string, allowParked bool) (string, error) {
	if s.o.Gates.Closing.Load() {
		return "", errors.New("控制台正在关闭：不能再派发")
	}
	if s.o.Gates.Deleting.Load() {
		return "", errors.New("项目正在删除：不能再派发")
	}
	if s.o.Gates.Paused.Load() {
		return "", errors.New("项目已暂停：点「继续」后再派发")
	}
	if s.o.InstanceDispatch != nil {
		if lock := s.o.InstanceDispatch(); lock != nil {
			lock.Lock()
			defer lock.Unlock()
		}
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()

	in, ok := s.o.Store.GetIntent(id)
	if !ok {
		return "", fmt.Errorf("intent %s 不存在", id)
	}
	if resume && continuedFrom != "" && in.RunID != continuedFrom {
		return "", fmt.Errorf("意图已切换运行，拒绝续接过期 run %s", continuedFrom)
	}
	if limit := s.o.ProjectLimit(); limit > 0 && s.o.RunningIntentCount() >= limit {
		return "", fmt.Errorf("并发已到上限 %d：等一个 run 结束，或在「设置 → 项目并发」/ --max-runs 调大", limit)
	}
	if maxWorkers := s.o.MaxWorkers(); maxWorkers > 0 && s.o.GlobalRunning != nil {
		if running := s.o.GlobalRunning(); running >= maxWorkers {
			return "", fmt.Errorf("实例并发已到上限 %d（--max-workers）：等一个 run 结束再派发", maxWorkers)
		}
	}
	if in.Status == model.StatusRunning {
		return "", fmt.Errorf("intent %s 已在运行", id)
	}
	if in.Status == model.StatusParked && !allowParked {
		return "", fmt.Errorf("意图 %s 已停放：请先由操作员或指挥官重开", id)
	}
	run, nodeID, err := s.o.PlanRun(in, continuedFrom)
	if err != nil {
		return "", err
	}

	run.AutoRedispatchedFrom = autoRedispatchedFrom
	run.DispatchedBy = dispatchedBy

	s.mu.Lock()
	if s.o.Gates.Paused.Load() || s.o.Gates.Deleting.Load() || s.o.Gates.Closing.Load() {
		s.mu.Unlock()
		return "", errors.New("项目已暂停、正在删除或控制台关闭：不能再派发")
	}
	claimed, run, err := s.o.Store.StartIntentRun(id, nodeID, owner, run)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s.cancels[run.ID] = cancel
	s.mu.Unlock()
	claimed.Profile = run.Profile
	go func() {
		defer cancel(nil)
		defer func() {
			s.mu.Lock()
			delete(s.cancels, run.ID)
			delete(s.canceled, run.ID)
			delete(s.cancelReasons, run.ID)
			delete(s.cancelCauses, run.ID)
			s.mu.Unlock()
		}()
		s.o.Dispatch(ctx, claimed, run.ID, nodeID, resume, prompt, keepPrompt, lead, leadActor, dispatchedBy)
	}()
	return run.ID, nil
}

func (s *Service) Finish(runID, intentID, status, reason string, res executor.Result, declared int) {
	if run, ok := s.o.Store.GetRun(runID); !ok || run.IntentID != intentID {
		log.Printf("finish %s: run 不存在或不属于意图 %s", runID, intentID)
		return
	}
	if s.o.RevokeRun != nil {
		s.o.RevokeRun(runID)
	}
	s.o.RemoveRunIdentity(intentID, runID)
	now := time.Now()
	cause := ""
	if status == model.RunCanceled {
		cause = s.CancelCause(runID)
		if cause == "" {
			cause = model.CancelCauseOperator
		}
	}
	committedFacts := s.o.Store.RunFactCount(runID)
	applied, runErr := s.o.Store.FinishRunningRun(runID, func(r *model.Run) {
		r.Status = status
		r.EndedAt = &now
		r.ExitReason = reason
		r.CancelCause = cause
		r.Events = res.Events
		r.DeclaredFacts = max(declared, committedFacts)
		r.StopReason = res.StopReason
		r.FailureClass = res.FailureClass
		if s.o.Redact != nil {
			r.LastState = s.o.Redact(res.LastState)
		} else {
			r.LastState = res.LastState
		}
		r.Compacted = r.Compacted || res.Compacted
		if res.CompactionUnknown {
			r.CompactionUnknown = true
		}
		r.Tokens = res.Tokens
		r.Usage = executor.UsageOf(res)
		r.UsageSource = res.UsageSource
		r.EvalRounds = res.EvalRounds
		r.EvalMaxRounds = res.EvalMaxRounds
		r.EvalPass = res.EvalPass
		r.EvalReason = res.EvalReason
		if res.EvalStop != nil {
			stop := *res.EvalStop
			r.EvalStop = &stop
		}
		if res.SessionActivity != "" {
			r.SessionActivity = res.SessionActivity
		}
		if len(res.Children) > 0 {
			r.ChildUsage = &model.ChildUsage{
				Tokens: res.ChildUsage.Tokens, InputTokens: res.ChildUsage.InputTokens,
				OutputTokens: res.ChildUsage.OutputTokens, CachedInputTokens: res.ChildUsage.CachedInputTokens,
				CacheWriteTokens: res.ChildUsage.CacheWriteTokens, UsageRequests: res.ChildUsage.UsageRequests,
				UsageMissing: res.ChildUsage.UsageMissing, UsageKnown: res.ChildUsage.UsageKnown,
			}
		}
		if res.ContextTokens > r.ContextTokens {
			r.ContextTokens = res.ContextTokens
		}
		if res.FinalContextTokens > 0 {
			r.FinalContextTokens = res.FinalContextTokens
		}
		if res.ContextWindow > 0 {
			r.ContextWindow = res.ContextWindow
		}
	})
	if runErr != nil {
		log.Printf("finish %s: 保存运行结果失败：%v", runID, runErr)
		return
	}
	if !applied {
		r, found := s.o.Store.GetRun(runID)
		in, owned := s.o.Store.GetIntent(intentID)
		if !found || r.Status != status || !owned || in.RunID != runID || in.Status != model.StatusRunning {
			return
		}
		cause = r.CancelCause
	}
	outcome, settleErr := s.o.Store.SettleIntentForRun(intentID, runID, status, cause)
	if settleErr != nil {
		log.Printf("finish %s: 结算意图失败：%v", runID, settleErr)
		return
	}
	if outcome.Stale {
		return
	}
	if s.o.AfterProviderFailure != nil {
		go s.o.AfterProviderFailure(runID, intentID, status, res)
	}
	go s.o.AfterSettle(intentID, runID, status)
	if status != model.RunFailed && cause != model.CancelCauseActionWait && cause != model.CancelCauseOperatorWait {
		wake := "intent_" + status
		if cause == model.CancelCauseWatchdog {
			wake = "watchdog"
		}
		s.o.WakeDecider(wake)
	}
}

func (s *Service) ReconcileAfterRestart() (int, error) {
	now := time.Now()
	settled := 0
	for _, r := range s.o.Store.Runs() {
		changed := false
		switch {
		case r.Status == model.RunRunning:
			if s.RunActive(r.ID) {
				continue
			}
			if changedRun, err := s.o.Store.FinishRunningRun(r.ID, func(x *model.Run) {
				x.Status = model.RunCanceled
				x.CancelCause = model.CancelCauseRestart
				x.EndedAt = &now
				if x.ExitReason == "" {
					x.ExitReason = "上个进程退出时该运行仍在执行"
				}
				x.ExitReason = "进程重启对账：" + x.ExitReason
			}); err != nil {
				return settled, fmt.Errorf("重启对账写入运行 %s：%w", r.ID, err)
			} else if !changedRun {
				continue
			}
			settled++
			changed = true
			s.restarted.Store(true)
		case r.Status == model.RunCanceled && r.CancelCause == model.CancelCauseRestart:
		default:
			continue
		}
		if r.Purpose == "commander" {
			continue
		}
		in, ok := s.o.Store.GetIntent(r.IntentID)
		if !ok || in.RunID != r.ID || in.Status != model.StatusRunning {
			continue
		}
		_, applied, err := s.recoverInterruptedIntent(in, true)
		if err != nil {
			return settled, fmt.Errorf("重启对账修复运行 %s 的意图 %s：%w", r.ID, in.ID, err)
		}
		if applied && !changed {
			settled++
			s.restarted.Store(true)
		}
	}
	return settled, nil
}

func (s *Service) Recover() (int, error) {
	if err := s.o.Store.RecoverHandoffs(); err != nil {
		return 0, fmt.Errorf("重启对账恢复交接：%w", err)
	}
	return s.ReconcileAfterRestart()
}

func (s *Service) ReapOrphans() {
	s.mu.Lock()
	active := make(map[string]bool, len(s.cancels))
	for id := range s.cancels {
		active[id] = true
	}
	s.mu.Unlock()

	now := time.Now()
	for _, r := range s.o.Store.Runs() {
		if r.Purpose != "" {
			continue
		}
		if r.Status != model.RunRunning || active[r.ID] || now.Sub(r.StartedAt) < 2*time.Minute {
			continue
		}
		if changedRun, err := s.o.Store.FinishRunningRun(r.ID, func(x *model.Run) {
			x.Status = model.RunCanceled
			x.CancelCause = model.CancelCauseWatchdog
			x.EndedAt = &now
			x.ExitReason = "守卫回收：未找到该运行的调度句柄"
		}); err != nil {
			log.Printf("守卫回收运行 %s 失败：%v", r.ID, err)
			continue
		} else if !changedRun {
			continue
		}
		if in, ok := s.o.Store.GetIntent(r.IntentID); ok && in.RunID == r.ID {
			if in.Status == model.StatusRunning {
				_, applied, err := s.recoverInterruptedIntent(in, true)
				if err != nil {
					log.Printf("回收意图 %s 失败：%v", in.ID, err)
				}
				if !applied {
					continue
				}
				s.o.WakeDecider("watchdog")
			}
		}
	}
}

func (s *Service) ReapIdle(idleTimeout time.Duration) {
	if idleTimeout <= 0 {
		return
	}
	now := time.Now()
	for _, r := range s.o.Store.Runs() {
		if r.Status != model.RunRunning || r.Purpose != "" {
			continue
		}
		last := r.StartedAt
		if r.LastEventAt != nil {
			last = *r.LastEventAt
		}
		idle := now.Sub(last)
		if r.SessionActivity == executor.SessionActivityActive {
			continue
		}
		if idle < idleTimeout {
			continue
		}
		in, ok := s.o.Store.GetIntent(r.IntentID)
		if !ok || in.RunID != r.ID || in.Status != model.StatusRunning {
			continue
		}
		reason := fmt.Sprintf("守卫取消：距最近运行事件（或运行开始）已 %s，静默阈值 %s", idle.Round(time.Second), idleTimeout)
		if n := len(r.OpenToolCalls); n > 0 {
			reason += fmt.Sprintf("，%d 个工具调用尚未收到结果", n)
		}
		if r.SessionActivity == executor.SessionActivityUnknown {
			reason += "；子会话观测未知，不推断其仍在活动"
		}
		if _, applied, err := s.o.Store.UpdateIntentIfCurrent(in.ID, in.Status, r.ID, func(i *model.Intent) {
			i.StoppedBy = model.StopActorWatchdog
			i.StoppedReason = reason
		}); err != nil || !applied {
			continue
		}
		if err := s.CancelRunWithReason(r.ID, reason); err == nil {
			log.Printf("watchdog: run %s idle %s, canceled", r.ID, idle.Round(time.Second))
		}
	}
}

func (s *Service) ReapDanglingIntents() {
	now := time.Now()
	for _, in := range s.o.Store.ListIntents() {
		if in.Status != model.StatusRunning {
			continue
		}
		run, ok := model.Run{}, false
		if in.RunID != "" {
			run, ok = s.o.Store.GetRun(in.RunID)
		}
		if ok && run.Status == model.RunRunning {
			continue
		}
		if ok && run.EndedAt != nil && now.Sub(*run.EndedAt) < time.Minute {
			continue
		}
		if !ok && now.Sub(in.UpdatedAt) < time.Minute {
			continue
		}

		outcome, err := s.o.Store.SettleIntentForRun(in.ID, in.RunID, run.Status, run.CancelCause)
		if err != nil {
			log.Printf("watchdog: 对账意图 %s 失败：%v", in.ID, err)
			continue
		}
		if outcome.Stale {
			continue
		}
		log.Printf("watchdog: 意图 %s 是 running，但 run %s 已是 %s；对账为 %s", in.ID, in.RunID, run.Status, outcome.Status)
		s.o.WakeDecider("watchdog")
	}
}

func (s *Service) recoverInterruptedIntent(in model.Intent, uncount bool) (model.Intent, bool, error) {
	return s.o.Store.UpdateIntentIfCurrent(in.ID, in.Status, in.RunID, func(i *model.Intent) {
		i.ClaimedBy = ""
		if i.Wait != nil {
			i.Status = model.StatusWaiting
		} else {
			i.Status = model.StatusPending
			if uncount {
				uncountAttempt(i)
			}
		}
	})
}
