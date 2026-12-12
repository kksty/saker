// Package lifecycle owns the non-HTTP run lifecycle of a project: admission
// gates, the single claim of a direction, the live-run registries and their
// cancellation causes, settlement transitions, crash recovery and the
// watchdog reapers.
//
// The HTTP layer keeps what is HTTP — decoding, identity/ownership mapping,
// prompt and journal assembly, views — and supplies it as Options seams. There
// is exactly one implementation of the lifecycle: api handlers call this
// service rather than keeping a second copy of the state machine.
//
// The service is per project. The atomics in Gates are process/project lifetime
// flags that other API handlers already read (pause, delete, shutdown, review
// pause); the service is the one component that decides what those gates mean
// for dispatch and cancellation.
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

// Gates are the project's admission switches. They are shared with the API
// handlers that display or flip them; the lifecycle service is the writer for
// pause/delete/shutdown dispatch semantics.
type Gates struct {
	Closing  *atomic.Bool
	Paused   *atomic.Bool
	Deleting *atomic.Bool
}

// Options are the dependencies the API supplies. A nil required callback is a
// programming error and New panics: a silently missing admission check would be
// a security hole, not a degraded mode.
type Options struct {
	Store *store.Store
	Gates Gates

	// InstanceDispatch returns the hub's cross-project admission mutex. It is a
	// getter rather than a value because the hub assigns the field after New.
	// A nil getter (or nil result) keeps the per-project dispatchMu alone, which
	// is what bare tests use.
	InstanceDispatch func() *sync.Mutex

	// Capacity reads are callbacks, not copied values: the console and tests
	// edit project and instance caps at runtime.
	ProjectLimit       func() int
	RunningIntentCount func() int
	MaxWorkers         func() int
	GlobalRunning      func() int

	// PlanRun resolves node and model binding and returns the run row whose
	// frozen versions the claim will persist. It must not claim the intent.
	PlanRun func(in model.Intent, continuedFrom string) (model.Run, string, error)
	// Dispatch runs one admitted run to settlement. The service owns the
	// goroutine and the cancel handle; Dispatch owns prompt/session/journal.
	Dispatch func(ctx context.Context, in model.Intent, runID, nodeID string, resume bool, prompt string, keepPrompt bool)

	// Settlement seams keep journal/identity/ingest/prompt in the API.
	RevokeRun            func(runID string)
	RemoveRunIdentity    func(intentID, runID string)
	Redact               func(string) string
	AfterSettle          func(intentID, runID, status string)
	WakeDecider          func(reason string)
	AfterProviderFailure func(runID, intentID, status string, res executor.Result)

	// Pump is the API scheduler; Recover and the reapers wake it after a fix.
	Pump func()
	// PauseDecider stops the commander during BeginShutdown; nil is allowed.
	PauseDecider func(reason string)
	// BrowserActiveCount reports in-flight native browser commands for WaitIdle.
	BrowserActiveCount func() int
}

// Service is the per-project lifecycle implementation.
type Service struct {
	o Options

	// mu guards the run registries. It is deliberately separate from the API
	// server's generic mutex so registry state has one owner.
	mu            sync.Mutex
	dispatchMu    sync.Mutex
	cancels       map[string]context.CancelCauseFunc
	canceled      map[string]bool
	cancelReasons map[string]string
	cancelCauses  map[string]string
	purposeRuns   map[string]*purposeRun
	reviewRuns    map[string]*purposeRun

	// restarted is consumed by the commander's first round after a crash sweep.
	restarted atomic.Bool
}

// purposeRun is one report or verifier run: the service only needs its cancel
// func and the structured cause the owner reports when it unregisters.
type purposeRun struct {
	cancel context.CancelFunc
	cause  string
}

// New builds the service. Required callbacks are validated by mustOptions.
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
		// The API only builds a service for a real project store; a nil store is
		// a bare test server, which has no lifecycle and must not construct one.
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

// ---- admission flags ----

// SetPaused arms/disarms the project-level dispatch gate.
func (s *Service) SetPaused(paused bool) { s.o.Gates.Paused.Store(paused) }

// SetDeleting closes dispatch for a project that is being removed.
func (s *Service) SetDeleting(deleting bool) { s.o.Gates.Deleting.Store(deleting) }

// Paused reports the project pause flag.
func (s *Service) Paused() bool { return s.o.Gates.Paused.Load() }

// Deleting reports the project deletion flag.
func (s *Service) Deleting() bool { return s.o.Gates.Deleting.Load() }

// Closing reports the process shutdown flag.
func (s *Service) Closing() bool { return s.o.Gates.Closing.Load() }

// Restarted reports whether a crash sweep settled leftover runs. The commander
// consumes it once so its first round knows the note may name cancelled runs.
func (s *Service) Restarted() bool { return s.restarted.Load() }

// TakeRestarted consumes the crash-recovery flag exactly once.
func (s *Service) TakeRestarted() bool { return s.restarted.CompareAndSwap(true, false) }

// ---- run registry: cancellation and tracking ----

// CancelRun stops a live run on the operator's behalf.
func (s *Service) CancelRun(runID string) error {
	return s.CancelRunWithCause(runID, model.CancelCauseOperator, "已取消（人工或重派）")
}

// CancelRunWithCause stops a live run and records the structured cause so the
// console can tell a continuation from a failure. The cause also travels on the
// run's context: the executor reads it to tell a stop from a steer, which ends
// the turn but leaves the session's subagents to the next run.
func (s *Service) CancelRunWithCause(runID, cause, reason string) error {
	return s.cancelWithCause(runID, cause, reason)
}

// CancelRunWithReason is the watchdog's version: the run log says why the
// control plane stopped it, not "a human did it".
func (s *Service) CancelRunWithReason(runID, reason string) error {
	return s.cancelWithCause(runID, model.CancelCauseWatchdog, reason)
}

func (s *Service) cancelWithCause(runID, cause, reason string) error {
	s.mu.Lock()
	if p, ok := s.reviewRuns[runID]; ok {
		// A verifier run has no intent to return to pending; it only needs the
		// cancel func and the structured cause when it settles.
		p.cause = cause
		s.mu.Unlock()
		p.cancel()
		return nil
	}
	if p, ok := s.purposeRuns[runID]; ok {
		// A purpose run has no intent to return to pending either.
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

// CancelReason is the human-readable reason the control plane recorded for a
// run's stop, "" when none was recorded. It is the run log's "why", not a
// verdict.
func (s *Service) CancelReason(runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelReasons[runID]
}

// AdoptRun registers a boot-time takeover observer as the live cancel handle of
// a run whose host turn is still running. The observer owns the row (it is what
// keeps ReconcileAfterRestart and ReapOrphans away from it) and the existing
// cancel paths — operator stop, park, project pause, delete, shutdown and the
// idle watchdog — reach it through the same registry a dispatched run uses.
//
// A pause is deliberately not a reason to cancel here: at boot the project is
// paused only until recovery finishes, while the host turn is already running.
// Closing and deleting are the gates that must not be raced.
//
// The returned release is idempotent and must run after the observer settled
// the run (the settlement reads the recorded cause).
//
// An adopted observer has no executor to read a context cause: it settles with
// the cause this registry recorded, so its context only has to end.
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

// CancelCause is the structured reason a canceled run ended, "" when it did not
// go through the registry.
func (s *Service) CancelCause(runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelCauses[runID]
}

// SetCancelCause records why a run ended for paths that do not go through
// cancelWithCause (today: the context deadline in dispatch).
func (s *Service) SetCancelCause(runID, cause string) {
	s.mu.Lock()
	s.cancelCauses[runID] = cause
	s.mu.Unlock()
}

// WasCanceled reports whether the control plane asked this run to stop.
func (s *Service) WasCanceled(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canceled[runID]
}

// RunActive reports whether any registry still owns a cancel handle for the run.
// It is the browser lease's "holder is still exiting" check.
func (s *Service) RunActive(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancels[runID] != nil || s.purposeRuns[runID] != nil || s.reviewRuns[runID] != nil
}

// BeginDrain seals admission for a bounded stop: it closes the process-lifetime
// gate and pauses the decider, but deliberately does not cancel the live runs.
// A graceful stop gives them their evidence window first (DrainRunning), then
// cancels with the restart cause. A child settling to pending during the window
// must not be picked up by the pump either, which is why the gate closes here.
func (s *Service) BeginDrain() {
	s.o.Gates.Closing.Store(true)
	if s.o.PauseDecider != nil {
		s.o.PauseDecider("控制台正在关闭")
	}
}

// BeginShutdown seals admission before canceling runs. A child settling to
// pending must not be picked up by the pump during process exit. It is BeginDrain
// followed by the immediate CancelAll; callers that want the bounded evidence
// window use BeginDrain + DrainRunning instead.
func (s *Service) BeginShutdown() int {
	s.BeginDrain()
	return s.CancelAll()
}

// CancelAll cancels the current run snapshot without sealing new admission.
func (s *Service) CancelAll() int {
	return s.CancelAllWithCause(model.CancelCauseRestart, "项目停止：取消所有运行")
}

// CancelAllWithCause is CancelAll with a structured reason recorded on every
// stopped run. Purpose runs settle as canceled with that cause.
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

// CancelProjectWorkWithCause stops what the project pause owns: intent runs and
// report runs. Verifier runs are deliberately not in this snapshot — a review is
// an operator-triggered re-proof and has its own switch (D137).
func (s *Service) CancelProjectWorkWithCause(cause, reason string) int {
	return s.CancelProjectWorkExcept(cause, reason, "")
}

// CancelProjectWorkExcept is CancelProjectWorkWithCause with one run excluded.
// The commander's standby round is the caller: it asked for the project to stop
// and must still be allowed to finish its answer, so it is not work the pause
// owns. Every other intent/report run is canceled as usual.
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

// TrackPurposeRun hands one report run to the lifecycle. The returned func
// unregisters it and reports the structured cancel cause ("" when nobody
// stopped it); report.Generate calls it exactly once after the executor returns
// and before the run row is settled.
func (s *Service) TrackPurposeRun(runID string, cancel context.CancelFunc) func() string {
	return s.trackPurposeRun(runID, cancel, false)
}

// TrackCloseoutRun admits one explicitly requested commander round while paused.
// It remains in purposeRuns so pause, delete and shutdown still cancel it.
func (s *Service) TrackCloseoutRun(runID string, cancel context.CancelFunc) func() string {
	return s.trackPurposeRun(runID, cancel, true)
}

func (s *Service) trackPurposeRun(runID string, cancel context.CancelFunc, closeout bool) func() string {
	s.mu.Lock()
	p := &purposeRun{cancel: cancel}
	// Close the gap between the preflight pause check and registration: pause
	// may already have taken its CancelAll snapshot by the time we get here.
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

// TrackReviewRun hands one verifier run to the lifecycle. The project pause does
// not cancel it: only delete or shutdown does.
func (s *Service) TrackReviewRun(runID string, cancel context.CancelFunc) func() string {
	s.mu.Lock()
	p := &purposeRun{cancel: cancel}
	// Close the gap between the preflight check and registration.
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

// untrackRun returns the idempotent unregister func shared by both trackers.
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

// WaitIdle reports whether every run of this project has finished, waiting up
// to d. A run that ignores its cancellation keeps the directory busy, and a
// delete must not race with it.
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

// RegistryEmpty reports whether no goroutine the service launched is still
// running: no cancel handles, no purpose or review trackers. It is the pure
// registry read WaitIdle builds on, without the run-table and browser signals
// a real instance adds on purpose — a test fixture may hold hand-built run
// rows that have no goroutine behind them, so a teardown that waited on the
// table would sit out its whole timeout on its own fixture data and then
// report not idle.
func (s *Service) RegistryEmpty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cancels) == 0 && len(s.purposeRuns) == 0 && len(s.reviewRuns) == 0
}

// hasPurposeRun reports a live verifier/report run. It is a read of the run
// table, not a registry: those runs have no cancel func to consult.
func (s *Service) hasPurposeRun() bool {
	for _, r := range s.o.Store.Runs() {
		if r.Status == model.RunRunning && r.Purpose != "" {
			return true
		}
	}
	return false
}

// CapacityError is an admission refusal caused by a concurrency cap, not by the
// direction's state. Scope names which cap (project or instance) so the API can
// record a participant's slot request without matching the message text.
type CapacityError struct {
	Scope string
	Limit int
}

func (e *CapacityError) Error() string {
	if e.Scope == "instance" {
		return fmt.Sprintf("实例并发已到上限 %d：等一个 run 结束，有空位时会通知你；或在运行时设置调大", e.Limit)
	}
	return fmt.Sprintf("并发已到上限 %d：等一个 run 结束，有空位时会通知你；或在「设置 → 项目并发」/ 运行时设置调大", e.Limit)
}

// HasCapacity reports whether the project has a free intent slot. The scheduler
// and the spawn precheck use it so "can I start another worker" has one answer.
func (s *Service) HasCapacity() bool {
	limit := s.o.ProjectLimit()
	return limit <= 0 || s.o.RunningIntentCount() < limit
}

// ProjectCapacity returns the live intent count and the project cap (0 = no
// cap) for messages that explain a refusal without guessing values.
func (s *Service) ProjectCapacity() (running, limit int) {
	return s.o.RunningIntentCount(), s.o.ProjectLimit()
}

// ---- start ----

// Start claims one direction and launches its run. It is the only admission
// entry point: handlers and the scheduler both call it, so the closing/deleting/
// paused gates, project/instance capacity, blocked premises, CAS claim
// and cancel-handle publication cannot drift between callers.
//
// resumed/prompt semantics are the caller's: a fresh brief, a continued turn, a
// wake or a replacement session all arrive here with the prompt already built
// (keeping prompt assembly in the API).
func (s *Service) Start(id, prompt, continuedFrom string, resume, keepPrompt bool, owner string) (string, error) {
	return s.start(id, prompt, continuedFrom, resume, keepPrompt, owner, "", "")
}

// StartAs records who called the start on the run row. The task book reads it as
// provenance ("who started this direction"), so the participant face can say a
// peer started it without inventing an actor. An empty actor is a scheduler
// start, not the operator.
func (s *Service) StartAs(id, prompt, continuedFrom string, resume, keepPrompt bool, owner, startedBy string) (string, error) {
	return s.start(id, prompt, continuedFrom, resume, keepPrompt, owner, "", startedBy)
}

// StartAutoRedispatch records provenance on the same transaction as the new run.
func (s *Service) StartAutoRedispatch(id, prompt, continuedFrom string, resume, keepPrompt bool, previousRun string) (string, error) {
	return s.start(id, prompt, continuedFrom, resume, keepPrompt, "", previousRun, "")
}

func (s *Service) start(id, prompt, continuedFrom string, resume, keepPrompt bool, owner, autoRedispatchedFrom, startedBy string) (string, error) {
	if s.o.Gates.Closing.Load() {
		return "", errors.New("控制台正在关闭：不能再派发")
	}
	if s.o.Gates.Deleting.Load() {
		return "", errors.New("项目正在删除：不能再派发")
	}
	if s.o.Gates.Paused.Load() {
		return "", errors.New("项目已暂停：点「继续」后再派发")
	}
	// Concurrent starts are serialized so the cap is a real cap: two API calls
	// arriving together must not both observe "one slot free".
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
	// State before capacity: only a direction that could start can be told "no
	// room". A running direction answers "已在运行" (the caller may have raced a
	// peer's start), and any other state is a state refusal. Otherwise the cap
	// refusal would be recorded as a slot request on a direction that is not
	// waiting for a slot at all.
	if in.Status == model.StatusRunning {
		return "", fmt.Errorf("intent %s 已在运行", id)
	}
	if in.Status != model.StatusPending && in.Status != model.StatusParked {
		return "", fmt.Errorf("intent %s 不能起跑（状态为 %s）", id, in.Status)
	}
	if limit := s.o.ProjectLimit(); limit > 0 && s.o.RunningIntentCount() >= limit {
		return "", &CapacityError{Scope: "project", Limit: limit}
	}
	if maxWorkers := s.o.MaxWorkers(); maxWorkers > 0 && s.o.GlobalRunning != nil {
		if running := s.o.GlobalRunning(); running >= maxWorkers {
			return "", &CapacityError{Scope: "instance", Limit: maxWorkers}
		}
	}
	run, nodeID, err := s.o.PlanRun(in, continuedFrom)
	if err != nil {
		return "", err
	}

	run.AutoRedispatchedFrom = autoRedispatchedFrom
	run.StartedBy = startedBy

	// Publish a cancel handle before returning the admitted run. A pause/cancel
	// racing goroutine startup must not miss a run already in the ledger.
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
		s.o.Dispatch(ctx, claimed, run.ID, nodeID, resume, prompt, keepPrompt)
	}()
	return run.ID, nil
}

// ---- settlement ----

// Finish applies one run's terminal status. It is the one place that turns
// "turn ended" into a run row and an intent state; callers must not settle
// directly.
//
// Settlement also drops the run's collaboration credential before the status is
// published: a finished run must not keep a resolvable token.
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
			// Every cancellation path records a cause; an unknown one is the
			// operator (the historical fallback).
			cause = model.CancelCauseOperator
		}
	}
	// Structured declarations commit while the run is live, so a run that
	// declared through the structured entry settles with declared==0 from the
	// file channel alone. The ledger rows this run produced are the real handoff
	// volume; take the larger of the two counts so both transports (and a run
	// that used both) report what it actually declared. Counted before the run
	// write: the count reads the same lock the update holds.
	committedFacts := s.o.Store.RunFactCount(runID)
	_, runErr := s.o.Store.UpdateRun(runID, func(r *model.Run) {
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
		// A typed compaction observed live already set the flag; settlement must
		// not erase it with a result that only carries the boolean (an older
		// transport, or a fixture that returns no result detail).
		r.Compacted = r.Compacted || res.Compacted
		r.Tokens = res.Tokens
		// One usage mapper for every run that reports cost: worker, commander and
		// purpose runs (executor.UsageOf). Unknown stays unknown (Known=false),
		// not a fabricated zero.
		r.Usage = executor.UsageOf(res)
		r.UsageSource = res.UsageSource
		r.EvalModelHash = res.EvalModelHash
		r.EvalRounds = res.EvalRounds
		r.EvalMaxRounds = res.EvalMaxRounds
		// The evaluator's verdict rides the run row like the round counters: nil
		// stays nil so "no verdict" never reads as "failed".
		r.EvalPass = res.EvalPass
		r.EvalReason = res.EvalReason
		// The eval stop line's decision is recorded in the same write as the
		// verdict it interrupted, so the run page does not have to replay the
		// journal to answer "why did the evaluator loop end". A later round
		// cannot arrive here: the stop cancelled the run.
		if res.EvalStop != nil {
			stop := *res.EvalStop
			r.EvalStop = &stop
		}
		if res.SessionActivity != "" {
			r.SessionActivity = res.SessionActivity
		}
		if len(res.Children) > 0 {
			// The subagent subtotal is part of Tokens/Usage above; keeping it
			// separately lets the durable projection add late child usage without
			// making the run's own coverage look measured.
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
		// The harness may have compacted the session during the turn. Keep its
		// post-compaction report separately so a continuation budgets against
		// what the session actually holds, not the pre-compaction peak.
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
	outcome, settleErr := s.o.Store.SettleIntentForRun(intentID, runID, status, cause)
	if settleErr != nil {
		log.Printf("finish %s: 结算意图失败：%v", runID, settleErr)
		return
	}
	if outcome.Stale {
		return
	}
	if status == model.RunFailed {
		// Retry-with-memory is IOA's job now: a message that was not delivered
		// live stays a saved record and the retry reads it from the native inbox.
		// There is no ledger queue to requeue.
	}
	// Provider auth/quota bookkeeping is independent of the business settlement:
	// a successful run on a profile must still end that profile's credential
	// failure episode even when the review phase owns the wake below. Keep it off
	// the finish path (rebuilding a host takes seconds) and run it exactly once,
	// before either settlement path.
	if s.o.AfterProviderFailure != nil {
		go s.o.AfterProviderFailure(runID, intentID, status, res)
	}
	go s.o.AfterSettle(intentID, runID, status)
	if cause != model.CancelCauseActionWait && cause != model.CancelCauseOperatorWait {
		s.o.WakeDecider("intent_" + status)
	}
}

// ---- crash recovery and watchdog reapers ----

// Zero-strategy contract (locked by discipline_test.go).
//
// What follows keeps the platform honest, not busy. It may converge rows a dead
// process left behind — cancel a run whose dispatcher vanished, release a claim
// no live run holds, settle a wait whose deadline passed — and it may tell the
// boot path that reconciliation finished. It must never:
//
//   - create, park or rewrite an intent;
//   - build or edit a task brief (it passes the prompt it was handed);
//   - choose what runs next (its only dispatch call is Options.Dispatch, for a
//     run the API already admitted and registered);
//   - import the decision or rendering layers (decider, api, board).
//
// The reason is not style. A reaper that starts deciding is invisible: it runs
// on a timer, has no round, no run row and no prompt, so its decisions cannot be
// reviewed, cancelled or attributed. Keep-alive and decisions stay in separate
// packages, and the test next to this file fails if they stop being separate.

// ReconcileAfterRestart is the crash sweep's settlement half: at startup no
// goroutine owns any run, so a recorded running row belongs to a process that is
// gone — unless a boot takeover observer has adopted it for a host turn that is
// still running (see AdoptRun); that row is left to the observer. It converges
// the remaining rows to canceled/restart, keeps the stop_reason the dead process
// had already recorded, and returns the direction to a retryable state without
// replaying anything.
//
// It never re-dispatches by itself: it only converges rows, and the boot path
// opens paused until it has finished. The hub's restart recovery is what clears
// that pause and lets the interrupted directions continue; an operator pause or a
// commander stop is left alone. It is idempotent and returns the number of rows
// it repaired; a second call returns 0.
func (s *Service) ReconcileAfterRestart() (int, error) {
	now := time.Now()
	settled := 0
	for _, r := range s.o.Store.Runs() {
		changed := false
		switch {
		case r.Status == model.RunRunning:
			// A run with a live cancel handle is being executed by this
			// process (a boot takeover observer adopted the host turn), not a
			// leftover of a dead process: it owns the row.
			if s.RunActive(r.ID) {
				continue
			}
			if _, err := s.o.Store.UpdateRun(r.ID, func(x *model.Run) {
				x.Status = model.RunCanceled
				x.CancelCause = model.CancelCauseRestart
				x.EndedAt = &now
				if x.ExitReason == "" {
					x.ExitReason = "上个进程退出时该运行仍在执行"
				}
				x.ExitReason = "进程重启对账：" + x.ExitReason
			}); err != nil {
				return settled, fmt.Errorf("重启对账写入运行 %s：%w", r.ID, err)
			}
			settled++
			changed = true
			s.restarted.Store(true)
		case r.Status == model.RunCanceled && r.CancelCause == model.CancelCauseRestart:
			// The previous attempt may have persisted the run before its intent.
		default:
			continue
		}
		if r.Purpose == "commander" {
			// A commander round has no intent to repair. Its pending input is
			// IOA mail read by the next prompt; there is no delivery row to
			// requeue.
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

// Recover repairs durable state left by the previous process.
func (s *Service) Recover() (int, error) {
	if err := s.o.Store.RecoverHandoffs(); err != nil {
		return 0, fmt.Errorf("重启对账恢复交接：%w", err)
	}
	return s.ReconcileAfterRestart()
}

// ReapOrphans returns a running intent run whose dispatcher vanished to
// pending. Purpose runs are not in the registry and may legitimately outlive the
// watchdog window, so they are left to Recover.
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
		// The young-run window covers the gap between AddRun and the moment
		// dispatch registers its cancel func.
		if r.Status != model.RunRunning || active[r.ID] || now.Sub(r.StartedAt) < 2*time.Minute {
			continue
		}
		if _, err := s.o.Store.UpdateRun(r.ID, func(x *model.Run) {
			x.Status = model.RunCanceled
			x.CancelCause = model.CancelCauseWatchdog
			x.EndedAt = &now
			x.ExitReason = "守卫回收：未找到该运行的调度句柄"
		}); err != nil {
			log.Printf("守卫回收运行 %s 失败：%v", r.ID, err)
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

// ReapIdle cancels a run that has emitted nothing for idleTimeout. It holds the
// intent before cancelling, so "canceled -> pending" (D19) does not immediately
// restart the stuck direction.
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
		// A child session with an open turn is actual work, not an inference
		// from tool calls: the parent can be silent while the child is busy, so
		// idle reaping waits. "unknown" is not evidence of activity; it falls
		// through to the normal idle rule and says so in the cancel reason.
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
		// Stamp the stop before cancelling, so the settlement keeps the
		// direction pending, stamped by the watchdog and out of automatic
		// dispatch, instead of reading the cancel cause as free work.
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

// ReapDanglingIntents repairs the other half of a crash between finish's two
// writes: a run reached a terminal state, but its intent stayed running. It
// applies the same settlement mapping as SettleIntentForRun to the recorded
// run outcome.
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

		// The crash sweep owns no mapping of its own: the run's recorded
		// outcome settles through the same table finish uses, so a recovered
		// row cannot disagree with a normally settled one. At startup this
		// ordering is guaranteed by Recover (cmd/saker/hub.go runs srv.Recover()
		// before go srv.Watch(ctx)): RecoverHandoffs runs first and parks a
		// direction with an interrupted handoff operation, so by the time the
		// patrol started here sees one it is already parked, not running.
		outcome, err := s.o.Store.SettleIntentForRun(in.ID, in.RunID, run.Status, run.CancelCause)
		if err != nil {
			log.Printf("watchdog: 对账意图 %s 失败：%v", in.ID, err)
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
