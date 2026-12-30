package decider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/completion"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/state"
	"github.com/kksty/saker/internal/store"
)

type Runner struct {
	Store            *store.Store
	State            *state.File
	ModelName        string
	ContextWindow    int
	Docs             func() string
	Debounce         time.Duration
	Heartbeat        time.Duration
	RoundTimeout     time.Duration
	RetryBase        time.Duration
	OnWake           func(reasons []string, heartbeat bool, promptBytes int)
	LogPath          string
	DispatchReady    func() error
	Commander        func(ctx context.Context, round string, resume bool) (RoundResult, error)
	Session          func() RoundContext
	Capacity         func() (running, limit int)
	InstanceCapacity func() (running, limit int)

	mu                sync.Mutex
	runMu             sync.Mutex
	cancelRound       context.CancelCauseFunc
	round             int
	last              *Decision
	lastSupervision   map[string]supervisionMark
	lastRecent        map[string]board.Item
	lastPromptRows    map[string]string
	tokens            int
	stalled           int
	lastContext       int
	lastCompacted     bool
	observedWindow    int
	handoffDone       bool
	handoffForced     bool
	handoffMissing    int
	handoffBypassed   bool
	handoffChurned    bool
	handoffRepeats    int
	noActionRounds    int
	handoffRound      bool
	pendingRotate     bool
	now               func() time.Time
	wake              chan string
	pendingForced     []string
	started           bool
	resched           chan struct{}
	retryPending      bool
	retryFailures     int
	deadlineAnnounced time.Time
	deliverySnooze    time.Time
	done              chan struct{}
	activity          Activity
	activityWake      string
	paused            bool
	selfPaused        bool
	pauseReason       string
	startedAt         time.Time
	retryAfter        time.Time
}

var ErrRoundTimeout = errors.New("本轮超过墙钟上限")

var ErrPaused = errors.New("操作员已暂停指挥官")

var ErrCommanderStalled = errors.New("指挥官模型连续空回复（model_stall）：本轮被存活检测取消")

func NewRunner(st *store.Store, mem *state.File, logPath string) *Runner {
	if mem != nil {
		mem.Bind(st)
	}
	r := &Runner{
		Store:        st,
		State:        mem,
		LogPath:      logPath,
		Debounce:     3 * time.Second,
		Heartbeat:    5 * time.Minute,
		RoundTimeout: 15 * time.Minute,
		wake:         make(chan string, 1),
		resched:      make(chan struct{}, 1),
	}
	if st != nil {
		r.stalled = st.StallRounds()
	}
	return r
}

func (r *Runner) SetModelName(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.ModelName = name
	r.mu.Unlock()
}

func (r *Runner) SetContextWindow(n int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.ContextWindow = n
	r.observedWindow = 0
	r.mu.Unlock()
}

func (r *Runner) SetRoundTimeout(d time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.RoundTimeout = d
	r.mu.Unlock()
}

type Status struct {
	Enabled            bool                     `json:"enabled"`
	Model              string                   `json:"model,omitempty"`
	Rounds             int                      `json:"rounds"`
	Tokens             int                      `json:"tokens_total"`
	Stalled            int                      `json:"stalled"`
	ContextTokens      int                      `json:"context_tokens,omitempty"`
	ContextWindow      int                      `json:"context_window,omitempty"`
	ContextPercent     *int                     `json:"context_percent,omitempty"`
	Compacted          bool                     `json:"compacted,omitempty"`
	HandoffMissing     int                      `json:"handoff_missing,omitempty"`
	HandoffReleased    bool                     `json:"handoff_released,omitempty"`
	NoActionRounds     int                      `json:"no_action_rounds,omitempty"`
	LastRoundAt        *time.Time               `json:"last_round_at,omitempty"`
	LastWake           string                   `json:"last_wake,omitempty"`
	LastDigest         string                   `json:"last_digest,omitempty"`
	LastError          string                   `json:"last_error,omitempty"`
	LastFallback       string                   `json:"last_fallback,omitempty"`
	LastActions        []Action                 `json:"last_actions,omitempty"`
	LastNotes          []string                 `json:"last_notes,omitempty"`
	LastAttention      []store.AttentionReason  `json:"last_attention,omitempty"`
	PendingAttention   []store.AttentionReason  `json:"pending_attention,omitempty"`
	AttentionDelivered bool                     `json:"attention_delivered,omitempty"`
	Activity           Activity                 `json:"activity"`
	HeartbeatSeconds   int                      `json:"heartbeat_seconds,omitempty"`
	Paused             bool                     `json:"paused,omitempty"`
	PausedReason       string                   `json:"paused_reason,omitempty"`
	UptimeSeconds      int                      `json:"uptime_seconds,omitempty"`
	RunTokensHour      int                      `json:"run_tokens_last_hour,omitempty"`
	SessionRounds      int                      `json:"session_rounds,omitempty"`
	SessionDropped     int                      `json:"session_dropped,omitempty"`
	Deadline           *store.CommanderDeadline `json:"deadline,omitempty"`
	WaitingOperator    *OperatorWait            `json:"waiting_operator,omitempty"`
}

type OperatorWait struct {
	Requests []string  `json:"requests"`
	Since    time.Time `json:"since"`
}

type Activity struct {
	Phase  string     `json:"phase"`
	Round  int        `json:"round,omitempty"`
	Wake   string     `json:"wake,omitempty"`
	Detail string     `json:"detail,omitempty"`
	Tool   string     `json:"tool,omitempty"`
	Since  *time.Time `json:"since,omitempty"`
}

func (r *Runner) setActivity(phase, detail string) {
	if r == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.paused && phase != "paused" {
		return
	}
	if r.activity.Phase == phase && r.activity.Detail == detail {
		return
	}
	r.activity = Activity{Phase: phase, Round: r.round, Wake: r.activityWake, Detail: detail, Since: &now}
}

func (r *Runner) Status() Status {
	if r == nil {
		return Status{Enabled: false}
	}
	pending := store.AttentionBatch{}
	var deadline *store.CommanderDeadline
	if r.Store != nil {
		pending = r.Store.CommanderAttention()
		if d, ok := r.Store.CommanderDeadline(); ok {
			deadline = &d
		}
	}
	waiting := r.operatorWait()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{
		Enabled:         r.ModelName != "" && r.Commander != nil,
		Model:           r.ModelName,
		Rounds:          r.round,
		Tokens:          r.tokens,
		Stalled:         r.stalled,
		ContextTokens:   r.lastContext,
		ContextWindow:   r.windowLocked(),
		ContextPercent:  (ContextStatus{Used: r.lastContext, Window: r.windowLocked()}).PercentPtr(),
		Compacted:       r.lastCompacted,
		HandoffMissing:  r.handoffMissing,
		HandoffReleased: r.handoffBypassed,
		NoActionRounds:  r.noActionRounds,
		Paused:          r.paused,
		PausedReason:    r.pauseReason,
		Activity:        r.activity,
		RunTokensHour:   hourlyRunTokens(r.Store, time.Now().Add(-time.Hour)),
		Deadline:        deadline,
		WaitingOperator: waiting,
	}
	if r.Heartbeat > 0 {
		st.HeartbeatSeconds = int(r.Heartbeat / time.Second)
	}
	if !r.startedAt.IsZero() {
		st.UptimeSeconds = int(time.Since(r.startedAt).Seconds())
	}
	if r.last != nil {
		at := r.last.At
		st.LastRoundAt = &at
		st.LastWake = r.last.Wake
		st.LastDigest = r.last.Digest
		st.LastError = r.last.Error
		st.LastFallback = r.last.Fallback
		st.LastActions = r.last.Actions
		st.LastNotes = r.last.Notes
		st.LastAttention = append([]store.AttentionReason(nil), r.last.Attention...)
		st.AttentionDelivered = r.last.AttentionDelivered
	}
	st.PendingAttention = pending.Reasons
	return st
}

func (r *Runner) Pause() {
	r.PauseFor("操作员暂停了指挥官：等你点「继续」")
}

func (r *Runner) PauseFor(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.paused = true
	r.selfPaused = false
	r.pauseReason = reason
	if r.cancelRound != nil {
		r.cancelRound(ErrPaused)
	}
drain:
	for {
		select {
		case <-r.wake:
		default:
			break drain
		}
	}
	r.pendingForced = nil
	r.mu.Unlock()
	if reason != "" {
		r.setActivity("paused", reason)
	}
}

func (r *Runner) StandbyFor(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.paused = true
	r.selfPaused = true
	r.pauseReason = reason
drain:
	for {
		select {
		case <-r.wake:
		default:
			break drain
		}
	}
	r.pendingForced = nil
	r.mu.Unlock()
	if reason != "" {
		r.setActivity("paused", reason)
	}
}

func (r *Runner) Resume() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.paused = false
	r.selfPaused = false
	r.retryAfter = time.Time{}
	r.retryFailures = 0
	r.retryPending = false
	r.pauseReason = ""
	r.mu.Unlock()
}

func (r *Runner) Paused() bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.paused
}

func (r *Runner) Wake(reason string) {
	r.wakeWith(reason, nil)
}

func (r *Runner) pendingForcedSnapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.pendingForced...)
}

func (r *Runner) clearPendingForcedLocked(delivered []string) {
	if len(delivered) == 0 || len(r.pendingForced) == 0 {
		return
	}
	remove := make(map[string]bool, len(delivered))
	for _, reason := range delivered {
		remove[reason] = true
	}
	kept := r.pendingForced[:0]
	for _, reason := range r.pendingForced {
		if !remove[reason] {
			kept = append(kept, reason)
		}
	}
	r.pendingForced = kept
}

func (r *Runner) wakeWith(reason string, onFull func()) {
	if r == nil {
		return
	}
	if reason == "" {
		reason = "change"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.paused {
		return
	}
	if isForced(reason) {
		queued := false
		for _, pending := range r.pendingForced {
			if pending == reason {
				queued = true
				break
			}
		}
		if !queued {
			r.pendingForced = append(r.pendingForced, reason)
		}
	}
	select {
	case r.wake <- reason:
		return
	default:
	}
	if !isForced(reason) {
		return
	}
	if onFull != nil {
		onFull()
	}
	select {
	case <-r.wake:
	default:
	}
	select {
	case r.wake <- reason:
	default:
	}
}

func (r *Runner) Start(ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return
	}
	r.started = true
	r.startedAt = time.Now()
	r.done = make(chan struct{})
	done := r.done
	r.mu.Unlock()
	r.seedContext()
	r.setActivity("idle", "等待第一次唤醒")
	go func() {
		defer close(done)
		r.loop(ctx)
	}()
}

func (r *Runner) Wait() {
	if r == nil {
		return
	}
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (r *Runner) windowLocked() int {
	if r.observedWindow > 0 {
		return r.observedWindow
	}
	return r.ContextWindow
}

func (r *Runner) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Runner) attention() store.AttentionBatch {
	if r.Store == nil {
		return store.AttentionBatch{Reasons: []store.AttentionReason{}}
	}
	return r.Store.CommanderAttentionAt(r.clock())
}

func (r *Runner) seedContext() {
	if r.Store == nil {
		return
	}
	var latest model.Run
	found := false
	for _, run := range r.Store.Runs() {
		if run.Purpose != "commander" {
			continue
		}
		if !found || run.StartedAt.After(latest.StartedAt) {
			latest, found = run, true
		}
	}
	if !found {
		return
	}
	used := latest.FinalContextTokens
	if used <= 0 {
		used = latest.ContextTokens
	}
	r.mu.Lock()
	if r.lastContext == 0 {
		r.lastContext = used
	}
	if latest.ContextWindow > 0 {
		r.observedWindow = latest.ContextWindow
	}
	if latest.HandoffCycle != nil {
		cycle := *latest.HandoffCycle
		r.handoffDone = cycle.Done
		r.handoffForced = cycle.Forced
		r.handoffMissing = cycle.Missing
		r.handoffBypassed = cycle.Released
		r.handoffChurned = cycle.Churned
		r.handoffRepeats = cycle.Repeats
		r.pendingRotate = cycle.RotatePending
		r.lastCompacted = cycle.LastCompacted
	} else if latest.HandoffDone {
		r.handoffDone = true
		r.pendingRotate = true
	}
	r.mu.Unlock()
}

func (r *Runner) handoffCycleLocked() model.HandoffCycle {
	return model.HandoffCycle{
		Done:          r.handoffDone,
		Forced:        r.handoffForced,
		Missing:       r.handoffMissing,
		Released:      r.handoffBypassed,
		Churned:       r.handoffChurned,
		Repeats:       r.handoffRepeats,
		RotatePending: r.pendingRotate,
		LastCompacted: r.lastCompacted,
	}
}

type waitKind int

const (
	waitRetry waitKind = iota
	waitDeadline
	waitBeat
	waitDelivery
)

const wakeRetry = "retry"

func (r *Runner) heartbeatInterval() time.Duration {
	if r.Heartbeat > 0 {
		return r.Heartbeat
	}
	return 5 * time.Minute
}

func (r *Runner) nextHeartbeatAt(hb time.Duration) time.Time {
	return r.clock().Add(hb + beatJitter(hb))
}

func (r *Runner) pendingCommanderDeliveryAt() (time.Time, bool) {
	if r.Store == nil || !r.needsAttention() {
		return time.Time{}, false
	}
	d, ok := r.Store.PendingDelivery("commander")
	if !ok {
		return time.Time{}, false
	}
	at := d.NextRetry
	if at.IsZero() {
		at = r.clock()
	}
	r.mu.Lock()
	snooze := r.deliverySnooze
	r.mu.Unlock()
	if snooze.After(at) {
		at = snooze
	}
	return at, true
}

func (r *Runner) handleWake(ctx context.Context, reason string) (*Decision, bool) {
	r.setActivity("debounce", "去抖：等这一阵变化安静下来")
	reason, ok := r.debounce(ctx, reason)
	if !ok {
		return nil, false
	}
	d := r.Run(ctx, reason, isForced(reason))
	r.scheduleRetry(d)
	return d, true
}

func (r *Runner) loop(ctx context.Context) {
	hb := r.heartbeatInterval()
	nextBeat := r.nextHeartbeatAt(hb)
	for {
		wait, armed := r.untilNext(nextBeat)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.resched:
			timer.Stop()
		case <-timer.C:
			if r.Paused() {
				nextBeat = r.nextHeartbeatAt(hb)
				continue
			}
			if armed == waitBeat || armed == waitDelivery {
				select {
				case reason := <-r.wake:
					d, ok := r.handleWake(ctx, reason)
					if !ok {
						return
					}
					if d != nil || armed == waitBeat {
						nextBeat = r.nextHeartbeatAt(hb)
					}
					continue
				default:
				}
			}
			var d *Decision
			switch armed {
			case waitBeat:
				nextBeat = r.nextHeartbeatAt(hb)
				if r.needsAttention() && r.heartbeatWorthwhile() {
					d = r.Run(ctx, "heartbeat", false)
				} else {
					r.setActivity("idle", r.heartbeatIdleDetail())
				}
			case waitDelivery:
				due, ok := r.pendingCommanderDeliveryAt()
				if !ok || r.clock().Before(due) {
					continue
				}
				d = r.Run(ctx, "heartbeat", false)
				if d == nil {
					r.mu.Lock()
					r.deliverySnooze = r.clock().Add(retryBackoff(1, r.RetryBase, hb))
					r.mu.Unlock()
					nextBeat = r.nextHeartbeatAt(hb)
				}
			case waitDeadline:
				r.wakeForDeadline()
			default:
				r.mu.Lock()
				r.retryPending = false
				r.mu.Unlock()
				d = r.Run(ctx, wakeRetry, false)
			}
			r.scheduleRetry(d)
			if d != nil {
				r.mu.Lock()
				r.deliverySnooze = time.Time{}
				r.mu.Unlock()
				nextBeat = r.nextHeartbeatAt(hb)
			}
		case reason := <-r.wake:
			timer.Stop()
			d, ok := r.handleWake(ctx, reason)
			if !ok {
				return
			}
			if d != nil {
				r.mu.Lock()
				r.deliverySnooze = time.Time{}
				r.mu.Unlock()
				nextBeat = r.nextHeartbeatAt(hb)
			}
		}
	}
}

func (r *Runner) untilNext(nextBeat time.Time) (time.Duration, waitKind) {
	var deadline store.CommanderDeadline
	hasDeadline := false
	if r.Store != nil {
		deadline, hasDeadline = r.Store.CommanderDeadline()
	}
	deliveryAt, hasDelivery := r.pendingCommanderDeliveryAt()
	now := r.clock()
	wait, kind := nextBeat.Sub(now), waitBeat
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.paused {
		if r.retryPending && !r.retryAfter.IsZero() {
			if w := r.retryAfter.Sub(now); w < wait {
				wait, kind = w, waitRetry
			}
		}
		if hasDelivery && !r.retryPending {
			if w := deliveryAt.Sub(now); w < wait {
				wait, kind = w, waitDelivery
			}
		}
		if hasDeadline && !r.deadlineAnnounced.Equal(deadline.DueAt) {
			if w := deadline.DueAt.Sub(now); w < wait {
				wait, kind = w, waitDeadline
			}
		}
	}
	if wait < 0 {
		wait = 0
	}
	return wait, kind
}

func (r *Runner) scheduleRetry(d *Decision) {
	if d == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retryPending = !d.AttentionDelivered && !r.retryAfter.IsZero() && r.clock().Before(r.retryAfter)
}

func (r *Runner) wakeForDeadline() {
	if r.Store == nil || r.Paused() {
		return
	}
	deadline, ok := r.Store.CommanderDeadline()
	if !ok {
		return
	}
	r.mu.Lock()
	due := !r.clock().Before(deadline.DueAt) && !r.deadlineAnnounced.Equal(deadline.DueAt)
	if due {
		r.deadlineAnnounced = deadline.DueAt
	}
	r.mu.Unlock()
	if due {
		r.Wake(wakeDeadline)
	}
}

func (r *Runner) Reschedule() {
	if r == nil {
		return
	}
	select {
	case r.resched <- struct{}{}:
	default:
	}
}

func (r *Runner) deadlineSection() string {
	if r.Store == nil {
		return ""
	}
	deadline, ok := r.Store.CommanderDeadline()
	if !ok {
		return ""
	}
	now := r.clock()
	line := "指挥官自设截止时间：" + deadline.DueAt.Format(time.RFC3339) +
		"（" + remainingText(now, deadline.DueAt) + "）。"
	if note := strings.TrimSpace(deadline.Note); note != "" {
		line += "备注：" + note
	}
	if !now.Before(deadline.DueAt) {
		r.mu.Lock()
		r.deadlineAnnounced = deadline.DueAt
		r.mu.Unlock()
	}
	return line + "\n"
}

func (r *Runner) deadlineDetail() string {
	detail := "指挥官自设的截止时间已到"
	if r.Store == nil {
		return detail
	}
	if deadline, ok := r.Store.CommanderDeadline(); ok {
		detail += "：" + deadline.DueAt.Format(time.RFC3339) + "（" + remainingText(r.clock(), deadline.DueAt) + "）"
		if note := strings.TrimSpace(deadline.Note); note != "" {
			detail += "。" + note
		}
	}
	return detail
}

func remainingText(now, due time.Time) string {
	lead, at := "剩余 ", due.Sub(now)
	if at < 0 {
		lead, at = "已到，超过 ", -at
	}
	minutes := int(at / time.Minute)
	if minutes < 1 {
		return lead + "不到 1 分钟"
	}
	if hours := minutes / 60; hours > 0 {
		return fmt.Sprintf("%s%d 小时 %d 分", lead, hours, minutes%60)
	}
	return fmt.Sprintf("%s%d 分钟", lead, minutes)
}

func (r *Runner) OperatorWait() *OperatorWait {
	if r == nil {
		return nil
	}
	return r.operatorWait()
}

func (r *Runner) operatorWait() *OperatorWait {
	if r.Store == nil || !r.idleGoalNeedsOperator() {
		return nil
	}
	reqs := r.Store.PendingOperatorRequests()
	if len(reqs) == 0 {
		return nil
	}
	wait := &OperatorWait{Since: reqs[0].CreatedAt}
	for _, req := range reqs {
		wait.Requests = append(wait.Requests, req.ID)
		if req.CreatedAt.Before(wait.Since) {
			wait.Since = req.CreatedAt
		}
	}
	return wait
}

func beatJitter(hb time.Duration) time.Duration {
	if hb <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(max(int64(hb/10), 1)))
}

func retryBackoff(failures int, base, heartbeat time.Duration) time.Duration {
	if base <= 0 {
		base = 30 * time.Second
	}
	d := base
	for i := 1; i < failures && (heartbeat <= 0 || d < heartbeat); i++ {
		if d > math.MaxInt64/2 {
			break
		}
		d *= 2
	}
	if heartbeat > 0 && d > heartbeat {
		d = heartbeat
	}
	return d
}

const wakeHandoffContinue = "handoff"

const wakeRestart = "restart"

const wakeDeadline = "deadline"

const wakeDispatchFailed = "dispatch_failed"

const WakeExpansionReview = "expansion_review"

func isForced(reason string) bool {
	return reason == "operator" || reason == "manual" || reason == "hint" || reason == "idle" ||
		reason == wakeHandoffContinue || reason == wakeRestart || reason == wakeDeadline ||
		reason == wakeRetry || reason == wakeDispatchFailed || reason == WakeExpansionReview
}

func explicitOperatorWake(reason string) bool {
	switch reason {
	case "operator", "manual", "hint", "idle":
		return true
	}
	return false
}

func attentionHasNativeRequest(a store.AttentionBatch) bool {
	for _, r := range a.Reasons {
		if r.Code == "native_request" {
			return true
		}
	}
	return false
}

func controlWake(reason string) bool {
	switch reason {
	case wakeDispatchFailed, wakeDeadline, wakeRetry, WakeExpansionReview:
		return true
	}
	return false
}

func forcedControlReason(reason, deadlineDetail string) (string, string) {
	switch reason {
	case wakeHandoffContinue:
		return "handoff_continue", "交接轮已写回笔记，下一轮会核对笔记与当前账本"
	case wakeRestart:
		return "restart_recovery", "控制面重启后自动恢复：核对断点与当前账本后继续"
	case wakeDeadline:
		return "commander_deadline", deadlineDetail
	case wakeRetry:
		return "retry", "上一轮判断没有完成交付，退避后自动重试"
	case wakeDispatchFailed:
		return "dispatch_failed", "一次自动派发未能启动，需要判断重试、换节点或停放"
	case WakeExpansionReview:
		return WakeExpansionReview, "开放目标且当前有空闲并发槽，没有未承接的已有意图；评估是否需要扩展下一步。只是评估：不自动派发，也不要求填满空槽；没有更接近可利用结果的下一步就写明原因"
	case "operator", "manual", "hint", "idle":
		return "explicit_wake", "操作员明确请求一次全局判断"
	}
	return "", ""
}

func (r *Runner) idleReplanSection(b board.View, handoff bool) string {
	if r == nil || r.Store == nil || !r.idleGoalNeedsOperator() {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n## 目标未达成，没有在办意图（本轮给出下一步，或写明卡点）\n")
	open := 0
	for _, g := range r.Store.Goals() {
		if g.Closed || g.Met {
			continue
		}
		fmt.Fprintf(&sb, "- 开放目标 %s：%s\n", g.ID, clipLine(g.Statement))
		open++
		if open >= 3 {
			break
		}
	}
	var pending []model.OperatorRequest
	for _, req := range r.Store.PendingOperatorRequests() {
		if req.Generic {
			pending = append(pending, req)
		}
	}
	if handoff {
		sb.WriteString("本轮交付交接笔记。记下拟议的下一步、具体的操作员请求或当前卡点，并写明判断依据。下一轮按当前有效指令与账本核对后再判断。\n")
	} else {
		sb.WriteString("本轮若确实无可推进，写明卡在哪、在等什么即可；也可以：\n")
		sb.WriteString("1. 派发或续跑一个在任务文档与内置约束范围内的意图；\n")
		sb.WriteString("2. 提交一条具体的操作员请求：`action` / `asset` / `impact` / `authorization`；回滚或清理办法与请求上限写进 `authorization`（有 `or_x` 用 `PUT $SAKER_BATTLE/operator-requests/or_x` 补，没有用 `POST $SAKER_BATTLE/operator-requests` 新建）；\n")
		sb.WriteString("3. 判定目标在任务文档与内置约束下不可达，写清缺哪一项口径或哪类证据，请操作员改口径或关闭目标。\n")
	}
	sb.WriteString("局部止损只关闭那一条，不等于项目停工。\n")
	for _, req := range pending {
		fmt.Fprintf(&sb, "- 待补明细：`%s`（当前：%s）。用 `PUT $SAKER_BATTLE/operator-requests/%s` 补齐 action/asset/impact/authorization（已有具体请求内容时）。\n", req.ID, clipLine(req.Action), req.ID)
	}
	sb.WriteString("\n")
	return sb.String()
}

const supervisionIdle = 5 * time.Minute

const stallEscalationRounds = 6

type supervisionMark struct {
	failures    int
	silentSince time.Time
}

func supervisionMarks(b board.View) map[string]supervisionMark {
	marks := make(map[string]supervisionMark, len(b.Supervision))
	for _, p := range b.Supervision {
		m := supervisionMark{failures: p.ToolFailures}
		if time.Duration(p.IdleSeconds)*time.Second >= supervisionIdle {
			m.silentSince = p.StartedAt
			if p.LastEventAt != nil {
				m.silentSince = *p.LastEventAt
			}
		}
		marks[p.Run] = m
	}
	return marks
}

func (r *Runner) heartbeatWorthwhile() bool {
	a := r.attention()
	if a.More || len(a.Reasons) > 0 {
		return true
	}
	b := board.Build(r.Store, 20)
	return r.supervisionWorthwhile(b)
}

func (r *Runner) heartbeatIdleDetail() string {
	if r.Store == nil {
		return "心跳：没有需要处理的变化"
	}
	open := false
	for _, g := range r.Store.Goals() {
		if !g.Closed && !g.Met {
			open = true
			break
		}
	}
	if !open {
		return "心跳：没有需要处理的变化"
	}
	for _, in := range r.Store.ListIntents() {
		if intentInFlight(in) {
			return "心跳：没有需要处理的变化"
		}
	}
	if reqs := r.Store.PendingOperatorRequests(); len(reqs) > 0 {
		return "目标未达成，没有在办意图：等操作员处理请求 " + reqs[0].ID
	}
	return "目标未达成，没有在办意图：等操作员下发或新意图"
}

func (r *Runner) idleGoalNeedsOperator() bool {
	if r.Store == nil {
		return false
	}
	open := false
	for _, g := range r.Store.Goals() {
		if !g.Closed && !g.Met {
			open = true
			break
		}
	}
	if !open {
		return false
	}
	intents := r.Store.ListIntents()
	if len(intents) == 0 {
		return false
	}
	for _, in := range intents {
		if intentInFlight(in) {
			return false
		}
	}
	return true
}

func intentInFlight(in model.Intent) bool {
	if model.Settled(in.Status) {
		return false
	}
	if in.Status == model.StatusPending && (in.StoppedBy != "" || in.StoppedReason != "") {
		return false
	}
	return true
}

func (r *Runner) supervisionWorthwhile(b board.View) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, m := range supervisionMarks(b) {
		seen := r.lastSupervision[id]
		if m.failures > seen.failures || (!m.silentSince.IsZero() && !m.silentSince.Equal(seen.silentSince)) {
			return true
		}
	}
	return false
}

func (r *Runner) debounce(ctx context.Context, reason string) (string, bool) {
	d := r.Debounce
	if d <= 0 {
		d = 3 * time.Second
	}
	t := time.NewTimer(d)
	defer t.Stop()
	deadline := time.NewTimer(5 * d)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return reason, false
		case <-t.C:
			return reason, true
		case <-deadline.C:
			return reason, true
		case next := <-r.wake:
			if isForced(next) || !isForced(reason) {
				reason = next
			}
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(d)
		}
	}
}

func (r *Runner) needsAttention() bool {
	if r.Store == nil {
		return false
	}
	return completion.NeedsAttention(r.Store.Goals(), r.Store.ListIntents())
}

func (r *Runner) workFinished() bool {
	if r.Store == nil {
		return false
	}
	return completion.WorkFinished(r.Store.Goals(), r.Store.ListIntents())
}

func (r *Runner) Run(ctx context.Context, wake string, force bool) *Decision {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	if r.Paused() && !CloseoutRound(ctx) {
		r.mu.Lock()
		reason := r.pauseReason
		r.mu.Unlock()
		if reason == "" {
			reason = "操作员暂停了指挥官：等你点「继续」"
		}
		r.setActivity("paused", reason)
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	ctx, cancelRound := context.WithCancelCause(ctx)
	r.mu.Lock()
	if r.paused && !CloseoutRound(ctx) {
		r.mu.Unlock()
		cancelRound(ErrPaused)
		return nil
	}
	r.cancelRound = cancelRound
	r.mu.Unlock()
	defer func() {
		cancelRound(nil)
		r.mu.Lock()
		r.cancelRound = nil
		r.mu.Unlock()
	}()
	force = force || isForced(wake)
	forcedPending := r.pendingForcedSnapshot()
	attention := r.attention()
	operatorRequest := attentionHasNativeRequest(attention)
	if !CloseoutRound(ctx) && r.workFinished() && !explicitOperatorWake(wake) && !operatorRequest {
		r.setActivity("idle", "目标与意图已收口：保持空闲，不自动调用指挥官")
		return nil
	}
	if !force && !r.needsAttention() && !operatorRequest {
		r.setActivity("idle", "目标与意图已收口，自动休眠；新增工作或人工唤醒后再决策")
		return nil
	}
	for i := 0; len(attention.Reasons) == 0 && i < 4; i++ {
		if err := r.Store.AdvanceCommanderAttention(attention.Through); err != nil {
			r.setActivity("blocked", "保存事件路由进度失败："+err.Error())
			return nil
		}
		if !attention.More {
			break
		}
		attention = r.attention()
	}
	if !force && len(attention.Reasons) == 0 && !r.supervisionWorthwhile(board.Build(r.Store, 20)) {
		r.setActivity("idle", "局部任务自行推进，暂无需要全局判断的新事件")
		return nil
	}
	if !force && wake != "heartbeat" && len(attention.Reasons) == 1 && attention.Reasons[0].Code == "context_unacknowledged" {
		r.setActivity("idle", "局部变化已路由；未确认的全局上下文留待心跳或显式重试")
		return nil
	}
	if r.Commander == nil {
		r.setActivity("blocked", "没有可用的模型：在「设置」里配置")
		return nil
	}
	r.mu.Lock()
	if (r.paused && !CloseoutRound(ctx)) || ctx.Err() != nil {
		r.mu.Unlock()
		return nil
	}
	modelName := r.ModelName
	roundTimeout := r.RoundTimeout
	retryAfter := r.retryAfter
	r.mu.Unlock()
	if !force && r.clock().Before(retryAfter) {
		r.setActivity("blocked", "上次调用未完成，事件已保留；等待恢复重试或操作员唤醒")
		return nil
	}
	if strings.TrimSpace(modelName) == "" {
		r.setActivity("blocked", "没有可用的模型：在「设置」里配置")
		return nil
	}
	b := board.Build(r.Store, 20)
	digest := board.Digest(b)

	if r.DispatchReady != nil {
		if err := r.DispatchReady(); err != nil {
			r.mu.Lock()
			r.retryFailures++
			r.retryAfter = r.clock().Add(retryBackoff(r.retryFailures, r.RetryBase, r.heartbeatInterval()))
			r.retryPending = true
			r.mu.Unlock()
			r.setActivity("blocked", err.Error())
			return nil
		}
	}
	deadlineDetail := r.deadlineDetail()

	r.mu.Lock()
	if (r.paused && !CloseoutRound(ctx)) || ctx.Err() != nil {
		r.mu.Unlock()
		return nil
	}
	r.round++
	marks := supervisionMarks(b)
	r.activityWake = wake
	d := &Decision{At: time.Now(), Round: r.round, Wake: wake, Digest: digest,
		Attention: attention.Reasons, AttentionThrough: attention.Through}
	heartbeat := len(d.Attention) == 0
	code, detail := "supervision", "需要检查未被局部承接的运行状态"
	if force {
		code, detail = forcedControlReason(wake, deadlineDetail)
		if code == "" {
			code, detail = "explicit_wake", "操作员明确请求一次全局判断"
		}
	}
	var control []store.AttentionReason
	addControl := func(c, detail string) {
		if c == "" {
			return
		}
		for _, existing := range control {
			if existing.Code == c {
				return
			}
		}
		control = append(control, store.AttentionReason{Code: c, Kind: "control", Detail: detail})
	}
	if len(d.Attention) == 0 {
		addControl(code, detail)
	} else if force && controlWake(wake) {
		addControl(code, detail)
	}
	for _, pending := range forcedPending {
		if pending == wake {
			continue
		}
		if len(attention.Reasons) > 0 && !controlWake(pending) {
			continue
		}
		pc, pd := forcedControlReason(pending, deadlineDetail)
		addControl(pc, pd)
	}
	d.Attention = append(d.Attention, control...)
	r.mu.Unlock()
	r.setActivity("board", "读图谱，整理本轮输入")

	stateText := ""
	var staleNoteFacts []string
	if r.State != nil {
		note, stateErr := r.State.Snapshot()
		if stateErr != nil {
			d.Error = "读取指挥官笔记：" + stateErr.Error()
			r.finish(d)
			r.setActivity("blocked", d.Error)
			return d
		}
		stateText = note.State
		ref := note.NoteRef
		d.NoteRead = &ref
		staleNoteFacts = r.Store.StaleNotebookFacts(note)
	}
	rc := RoundContext{}
	if r.Session != nil {
		rc = r.Session()
	}
	if r.State != nil {
		rc.StatePath = r.State.Path()
	}
	rc.NoteRead = d.NoteRead
	rc.StaleNoteFacts = staleNoteFacts
	if r.Capacity != nil {
		running, limit := r.Capacity()
		rc.Capacity = &Capacity{Running: running, Limit: limit}
	}
	if r.InstanceCapacity != nil {
		running, limit := r.InstanceCapacity()
		if rc.Capacity == nil {
			rc.Capacity = &Capacity{}
		}
		rc.Capacity.InstanceRunning, rc.Capacity.InstanceLimit = running, limit
	}
	r.mu.Lock()
	if d.NoteRead != nil {
		if r.last == nil {
			rc.NoteChanged = d.NoteRead.Version > 0
		} else if r.last.NoteRead != nil {
			rc.NoteChanged = *d.NoteRead != *r.last.NoteRead && !(d.NoteRead.Writer == "commander" && d.NoteRead.RunID != "" && d.NoteRead.RunID == r.last.RunID)
		}
	}
	rotated := false
	if r.pendingRotate {
		r.pendingRotate = false
		if rc.Resume {
			rc.Resume = false
			rc.Rotated = true
			rotated = true
			r.handoffDone = false
			r.handoffForced = false
			if !r.handoffChurned {
				r.handoffBypassed = false
			}
			r.handoffMissing = 0
			r.lastContext = 0
		}
	}
	ctxStatus := ContextStatus{
		Used:            r.lastContext,
		Window:          r.windowLocked(),
		Compacted:       r.lastCompacted,
		HandoffDone:     r.handoffDone,
		HandoffForced:   r.handoffForced,
		HandoffBypassed: r.handoffBypassed,
		HandoffChurned:  r.handoffChurned,
	}
	rc.Compacted = r.lastCompacted
	rc.Handoff = r.handoffRound
	if rotated {
		rc.Handoff = false
	}
	previousRecent := r.lastRecent
	previousPromptRows := r.lastPromptRows
	cycle := r.handoffCycleLocked()
	docs := r.Docs
	r.mu.Unlock()
	scope := ""
	if docs != nil {
		scope = docs()
	}
	r.setActivity("commander", "指挥官会话运行中")
	start := time.Now()
	roundCtx := ctx
	if roundTimeout > 0 {
		var cancel context.CancelFunc
		roundCtx, cancel = context.WithTimeoutCause(ctx, roundTimeout,
			fmt.Errorf("%w（%s）", ErrRoundTimeout, roundTimeout))
		defer cancel()
	}
	working, contextErr := retrieval.WorkingContext(r.Store, "commander")
	if contextErr != nil {
		d.Error = "读取工作上下文：" + contextErr.Error()
		r.finish(d)
		return d
	}
	if err := r.Store.BindCommanderDelivery(working.DeliveryID, attention); err != nil {
		d.Error = "绑定事件交付失败：" + err.Error()
		r.finish(d)
		return d
	}
	shown, showErr := r.Store.NoteDeliveryShown("commander", working.DeliveryID, r.clock())
	if showErr != nil {
		d.Error = "保存上下文交付尝试失败：" + showErr.Error()
		r.finish(d)
		return d
	}
	attentionJSON, _ := json.Marshal(d.Attention)
	lead := "## 本轮需要全局判断的原因\n" + string(attentionJSON) + "\n局部任务由其承接者继续推进；以下事件标识可跨重试保持稳定，不改变本轮指派。调用中断后先核对已登记动作与结果，未知效果不能盲目重放。\n"
	lead += r.deadlineSection()
	if !CloseoutRound(ctx) {
		lead += r.idleReplanSection(b, ctxStatus.Handoff())
	}
	projected, recent := recentForRound(b, previousRecent, rc, d)
	projected, currentPromptRows := incrementalForRound(projected, previousPromptRows, rc)
	section, boardBytes := commanderRoundPrompt(projected, stateText, scope, ctxStatus, rc)
	d.BoardBytes = boardBytes
	prompt := lead + section + contextDeliverySection(working, shown)
	if CloseoutRound(ctx) {
		prompt = "## 操作员请求指挥官收口\n项目保持暂停。本轮只核对当前目标与已有事实、证据，整理完成依据并通过 goals/{id}/complete 写入有证据的完成收据。不要派发新任务或新增探测；不满足目标时明确缺口，保留未达成状态，不得编造事实或把停止等同于完成。整理好笔记与操作员答复后结束本轮，等待操作员决定。\n\n" + prompt
	}
	d.PromptBytes = len(prompt)
	if strings.HasPrefix(stateSection(stateText, rc), StateFullHeader) {
		d.NoteBytes = len(strings.TrimSpace(stateText))
	}
	if r.OnWake != nil {
		reasons := make([]string, 0, len(d.Attention))
		for _, a := range d.Attention {
			reasons = append(reasons, a.Code)
		}
		r.OnWake(reasons, heartbeat, len(prompt))
	}
	roundCtx = context.WithValue(roundCtx, commanderDeliveryKey{}, working.DeliveryID)
	roundCtx = context.WithValue(roundCtx, commanderInputKey{}, CommanderInput{Round: d.Round, Note: d.NoteRead, Handoff: &cycle})
	res, err := r.Commander(roundCtx, prompt, rc.Resume)
	d.Handoff = ctxStatus.Handoff()
	d.Compacted = res.Compacted
	d.ContextTokens, d.ContextWindow = res.ContextTokens, res.ContextWindow
	if d.ContextWindow == 0 {
		d.ContextWindow = ctxStatus.Window
	}
	d.ContextPercent = (ContextStatus{Used: d.ContextTokens, Window: d.ContextWindow}).PercentPtr()
	d.NewFacts = len(r.Store.ListFacts("", 0)) - (b.Facts.Total + b.Facts.Withdrawn)
	timedOut := errors.Is(context.Cause(roundCtx), ErrRoundTimeout)
	d.MS = time.Since(start).Milliseconds()
	d.Tokens = res.Tokens
	d.Actions = res.Actions
	d.RunID = res.RunID
	after := uint64(0)
	if d.NoteRead != nil {
		after = d.NoteRead.Version
	}
	handoffReceipt, validReceipt := r.Store.ValidNoteHandoff(res.RunID, after)
	d.Model = modelName
	switch {
	case errors.Is(context.Cause(roundCtx), ErrPaused):
		d.Notes = append(d.Notes, "操作员暂停：本轮已取消，不再自动调用指挥官")
	case timedOut:
		d.Notes = append(d.Notes, fmt.Sprintf("本轮超过墙钟上限 %s，已截断：下一次唤醒重新决策（会话保留）", roundTimeout))
	case err != nil:
		d.Error = err.Error()
	default:
		d.Notes = append(d.Notes, "由 harness 指挥官会话执行（D78）")
	}
	if rc.Rotated {
		d.Notes = append(d.Notes, "交接回执有效：本轮按计划轮换到新指挥官会话（resume=false；计划内轮换，不是会话丢失；入口是笔记、board 与项目文档）")
	}
	r.mu.Lock()
	roundFinishedInput := err == nil && !timedOut && roundCtx.Err() == nil && (!r.paused || r.selfPaused || CloseoutRound(ctx))
	if roundFinishedInput {
		r.lastSupervision = marks
		if checkpointErr := r.Store.CompleteCommanderAttention(attention); checkpointErr != nil {
			d.Error = "模型调用已结束，但保存事件交付进度失败：" + checkpointErr.Error()
		} else {
			d.AttentionDelivered = true
			if d.BoardBytes > 0 {
				r.lastRecent = recent
				r.lastPromptRows = currentPromptRows
			} else {
				r.lastRecent = nil
				r.lastPromptRows = nil
			}
			r.clearPendingForcedLocked(forcedPending)
		}
	}
	if !d.AttentionDelivered {
		r.lastRecent = nil
		r.lastPromptRows = nil
		r.retryFailures++
		r.retryAfter = r.clock().Add(retryBackoff(r.retryFailures, r.RetryBase, r.heartbeatInterval()))
	} else {
		r.retryAfter = time.Time{}
		r.retryFailures = 0
	}
	r.mu.Unlock()
	r.mu.Lock()
	if res.ContextTokens > 0 {
		r.lastContext = res.ContextTokens
	}
	if res.ContextWindow > 0 {
		r.observedWindow = res.ContextWindow
	}
	if err == nil && !timedOut {
		r.lastCompacted = res.Compacted
	}
	thisHandoff := ctxStatus.Handoff() && err == nil && roundCtx.Err() == nil && (!r.paused || r.selfPaused || CloseoutRound(ctx))
	handoffWrote := thisHandoff && validReceipt
	if handoffWrote {
		r.handoffMissing = 0
		r.handoffBypassed = false
		r.handoffChurned = false
		r.pendingRotate = true
	} else if thisHandoff && !handoffWrote {
		r.handoffMissing++
	}
	if handoffWrote {
		d.HandoffReceipt = handoffReceipt
	}
	switch {
	case res.Compacted:
		r.handoffDone = false
		r.handoffForced = !ctxStatus.HandoffDone && !handoffWrote
		r.handoffBypassed = false
		r.handoffChurned = false
		if !ctxStatus.Handoff() {
			r.handoffMissing = 0
		}
	case thisHandoff && handoffWrote:
		r.handoffDone = true
		r.handoffForced = false
	case thisHandoff:
		r.handoffDone = false
	}
	if handoffWrote && !res.Compacted {
		r.handoffRepeats++
		if r.handoffRepeats >= MaxHandoffRepeats {
			r.handoffBypassed = true
			r.handoffChurned = true
			r.handoffForced = false
			d.Notes = append(d.Notes, fmt.Sprintf("看门狗：连续 %d 次有效交接后上下文仍在交接线以上（笔记可能过长）；已释放交接压力，继续当前工作并可精简笔记", r.handoffRepeats))
		}
	}
	if window := r.windowLocked(); window > 0 {
		status := ContextStatus{Used: r.lastContext, Window: window}
		if status.Known() && status.Used < status.HandoffAt() {
			r.handoffRepeats = 0
			if r.handoffChurned && !ctxStatus.Handoff() && !r.handoffForced {
				r.handoffChurned = false
				r.handoffBypassed = false
			}
		}
		if status.Known() && status.Used < status.WarnAt() {
			r.handoffDone = false
			if !ctxStatus.Handoff() && !r.handoffForced {
				r.handoffBypassed = false
				r.handoffChurned = false
				r.handoffMissing = 0
			}
		}
	}
	if r.handoffMissing >= MaxHandoffAttempts {
		r.handoffBypassed = true
		r.handoffChurned = false
		r.handoffForced = false
		d.Notes = append(d.Notes, "看门狗：交接连续 2 次无有效回执，已释放交接压力；未标记交接成功，请检查笔记接口与身份认证")
	}
	d.HandoffMissing, d.HandoffReleased, d.HandoffRepeats = r.handoffMissing, r.handoffBypassed, r.handoffRepeats
	if !ctxStatus.Handoff() && roundFinishedInput {
		acted := d.NewFacts > 0
		for _, action := range d.Actions {
			if action.Kind != "state" {
				acted = true
			}
		}
		if acted {
			r.noActionRounds = 0
		} else {
			r.noActionRounds++
		}
	}
	d.NoActionRounds = r.noActionRounds
	r.handoffRound = handoffWrote
	churnReleased := r.handoffChurned
	cycleState := r.handoffCycleLocked()
	r.mu.Unlock()
	var cycleStateErr error
	if res.RunID != "" && r.Store != nil {
		if err := r.Store.RecordRunHandoffCycle(res.RunID, cycleState); err != nil {
			cycleStateErr = err
			d.Notes = append(d.Notes, "记录交接周期状态失败："+err.Error())
		}
	}
	if ctxStatus.Handoff() {
		note := fmt.Sprintf("上下文 %d%%：本轮是交接轮，重写 state.md 后收口（D80）", ctxStatus.Percent())
		if churnReleased && handoffWrote {
			note += "；本轮回执有效，但连续有效交接未让上下文回到交接线以下，已释放交接压力"
		} else if d.HandoffReleased {
			note += "；没有写笔记的有效本轮版本回执，交接失败上限已触发，下一轮恢复处理工作"
		} else if !handoffWrote {
			note += "；但没有写笔记的有效本轮版本回执，下一轮会重试交接"
		}
		d.Notes = append(d.Notes, note)
	} else if roundFinishedInput {
		r.observeStall(d)
	}
	if handoffWrote {
		r.Wake(wakeHandoffContinue)
	}
	r.finish(d)
	if cycleStateErr != nil {
		r.setActivity("blocked", "记录交接周期状态失败："+cycleStateErr.Error())
	}
	return d
}

func recentForRound(b board.View, previous map[string]board.Item, rc RoundContext, d *Decision) (board.View, map[string]board.Item) {
	current := make(map[string]board.Item, len(b.RecentFindings)+len(b.RecentNotes))
	resumed := rc.Resume && !rc.Rotated && !rc.Compacted && !rc.Restarted && !rc.Handoff
	selectRows := func(rows []board.Item) []board.Item {
		shown := make([]board.Item, 0, len(rows))
		for _, row := range rows {
			current[row.ID] = row
			d.RecentRows++
			if row.Kind != "note" && len([]rune(row.Summary)) > board.PromptSummaryRunes {
				d.RecentTruncated++
			}
			if old, ok := previous[row.ID]; ok && reflect.DeepEqual(old, row) {
				d.RecentRepeated++
				if resumed {
					b.UnchangedRecent++
					continue
				}
			}
			shown = append(shown, row)
		}
		return shown
	}
	b.RecentFindings = selectRows(b.RecentFindings)
	b.RecentNotes = selectRows(b.RecentNotes)
	return b, current
}

func incrementalForRound(b board.View, previous map[string]string, rc RoundContext) (board.View, map[string]string) {
	resumed := rc.Resume && !rc.Rotated && !rc.Compacted && !rc.Restarted && !rc.Handoff
	if !resumed {
		previous = nil
	}
	return board.ApplyPromptDelta(b, previous)
}

type commanderDeliveryKey struct{}

type commanderInputKey struct{}

type CommanderInput struct {
	Round   int
	Note    *model.NoteRef
	Handoff *model.HandoffCycle
}

func CommanderRoundInput(ctx context.Context) CommanderInput {
	input, _ := ctx.Value(commanderInputKey{}).(CommanderInput)
	return input
}

func CommanderDeliveryID(ctx context.Context) string {
	id, _ := ctx.Value(commanderDeliveryKey{}).(string)
	return id
}

func contextDeliverySection(ctx retrieval.Context, d store.Delivery) string {
	if d.Attempts <= store.DeliveryPointerAfter {
		raw, _ := json.Marshal(ctx)
		return "\n## 可续读的工作上下文\n" + string(raw) +
			"\n这是本轮交付，不代表已经处理。考虑完这些变化与历史目录，或把待处理引用明确保存在笔记后，使用 context/ack 确认 delivery_id；未确认交付按退避重投，多次未确认后只展示摘要，原交付仍可查询。需要更多前提、历史与正文时可以继续查询检索接口。\n"
	}
	summary := struct {
		DeliveryID  string `json:"delivery_id"`
		Attempts    int    `json:"attempts"`
		Changes     int    `json:"changes"`
		SurveyFacts int    `json:"survey_facts"`
		Read        string `json:"read"`
		Acknowledge string `json:"acknowledge"`
		Note        string `json:"note"`
	}{
		DeliveryID:  ctx.DeliveryID,
		Attempts:    d.Attempts,
		Changes:     len(ctx.Changes.Changes),
		SurveyFacts: len(ctx.Survey.Facts),
		Read:        "GET $SAKER_BATTLE/context",
		Acknowledge: "POST $SAKER_BATTLE/context/ack",
		Note:        "同一交付已多次展示且未确认：本轮只给摘要，不重复全文；处理后仍要确认这个 delivery_id。",
	}
	raw, _ := json.Marshal(summary)
	return fmt.Sprintf("\n## 可续读的工作上下文（同一交付已展示 %d 次，本轮只给摘要）\n%s"+
		"\n这是本轮交付（摘要），不代表已经处理。需要全文时用 GET $SAKER_BATTLE/context；考虑完这些变化与历史目录，或把待处理引用明确保存在笔记后，使用 context/ack 确认 delivery_id。没有确认的交付会按退避继续重投。\n",
		d.Attempts, string(raw))
}

func (r *Runner) observeStall(d *Decision) {
	if r.Store == nil {
		return
	}
	obs, err := r.Store.ObserveDecisionRound(stallEscalationRounds)
	if err != nil {
		d.Notes = append(d.Notes, "记录连续无进展计数失败："+err.Error())
		return
	}
	r.mu.Lock()
	r.stalled = obs.Rounds
	r.mu.Unlock()
	if obs.Escalate {
		var changes []string
		for _, item := range []struct {
			label string
			count int
		}{
			{"新开", obs.Opened}, {"停放", obs.Parked}, {"停止", obs.Stopped},
		} {
			if item.count > 0 {
				changes = append(changes, fmt.Sprintf("%s %d 条", item.label, item.count))
			}
		}
		note := fmt.Sprintf("看门狗：连续 %d 个计入的决策轮没有新增验收证据（首次有效的当前断言核验、意图完成或目标完成回执）。新事实与死路线索属于知识计数，不会重置这个计数。", obs.Rounds)
		if len(changes) > 0 {
			note += "期间" + strings.Join(changes, "、") + "。"
		}
		d.Notes = append(d.Notes, note)
	}
}

func (r *Runner) finish(d *Decision) {
	r.mu.Lock()
	r.last = d
	r.tokens += d.Tokens
	r.mu.Unlock()
	r.appendLog(d)
	if r.Paused() {
		r.mu.Lock()
		reason := r.pauseReason
		r.mu.Unlock()
		if reason == "" {
			reason = "指挥官已暂停：等你点「继续」"
		}
		r.setActivity("paused", reason)
		return
	}
	r.setActivity("idle", idleDetail(d))
}

func idleDetail(d *Decision) string {
	switch {
	case d == nil:
		return "等待唤醒"
	case d.Error != "":
		return "上一轮出错：" + clipLine(d.Error)
	case len(d.Actions) == 0:
		if len(d.Notes) > 0 {
			return "上一轮没有动作：" + clipLine(d.Notes[0])
		}
		return "上一轮没有动作"
	}
	parts := make([]string, 0, 4)
	for i, a := range d.Actions {
		if i == 3 {
			parts = append(parts, "…")
			break
		}
		if a.Text != "" {
			parts = append(parts, a.Kind+" "+a.Text)
		} else {
			parts = append(parts, a.Kind)
		}
	}
	return "上一轮：" + clipLine(strings.Join(parts, " · "))
}

func clipLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	r := []rune(s)
	if len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func (r *Runner) appendLog(d *Decision) {
	if r.LogPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(r.LogPath), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(r.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
}

func ReadLog(path string, limit int) ([]Decision, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Decision{}, nil
		}
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if limit > 0 && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	out := make([]Decision, 0, len(lines))
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var d Decision
		if json.Unmarshal([]byte(ln), &d) == nil {
			out = append(out, d)
		}
	}
	return out, nil
}

func hourlyRunTokens(st *store.Store, since time.Time) int {
	total := 0
	for _, run := range st.Runs() {
		if run.StartedAt.After(since) {
			total += run.Tokens
		}
	}
	return total
}

type closeoutKey struct{}

func CloseoutRound(ctx context.Context) bool {
	value, _ := ctx.Value(closeoutKey{}).(bool)
	return value
}

func (r *Runner) RunCloseout(ctx context.Context) *Decision {
	return r.Run(context.WithValue(ctx, closeoutKey{}, true), "closeout", true)
}
