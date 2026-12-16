package store

// Child delegation and waits.
//
// Both are one atomic state change with the ledger, not a side table: a child
// intent, its parent link and the parent's wait must survive a restart together,
// and the "child finished before the wait was registered" race must be evaluated
// under the same lock that records the wait. Everything here runs under s.mu and
// persists with flush() (a wait/child is a change the commander must see).

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrWaitInvalid = errors.New("等待条件不合法")

type SettleOutcome struct {
	Status string
	Wake   bool
	Wait   *model.Wait
	// Stale means this run no longer owns a settlement transition. The
	// caller must not notify a parent or schedule a wake for this turn.
	Stale bool
}

// SettleIntentForRun applies one run's terminal status to its intent under the
// lock. It is the only place that turns "turn ended" into "done / waiting /
// pending / parked", so the child results and the parent state cannot disagree.
//
// The mapping, one row per outcome:
//
//	RunDone, every registered wait satisfied -> pending, wake pending.
//	RunDone, a wait still open               -> waiting.
//	RunDone, no wait                         -> done; the stop fields clear.
//	RunCanceled, stamped by anyone but the watchdog -> parked, whatever the
//	    run's cause says: somebody decided to stop the direction before it
//	    ended. The stamp decides the outcome; the cause is only consulted
//	    when there is no stamp.
//	RunCanceled, stamped by the watchdog    -> pending with the fields as
//	    written (timeout / idle reap): a liveness stop is not a decision to
//	    park, whatever cause the run carries.
//	RunCanceled, unstopped, cause operator / park / worker_kill -> parked,
//	    with the actor derived from the cause (only the operator can be
//	    behind all three).
//	RunCanceled, unstopped, cause model_stall -> pending, stopped by the
//	    watchdog: nobody decided against the work, it only stopped answering.
//	RunCanceled, unstopped, any other cause -> pending, untouched.
//	RunFailed                                -> pending with the failure on
//	    StoppedReason and StoppedBy empty: nobody decided to stop it.
//	Unknown run status                       -> pending with a recorded warning.
//
// Every canceled settlement refunds the attempt; a failure does not. An intent
// with a handoff in progress settles to pending — the replacement owner, not
// this run, decides the next state — unless a stop decision (a park, worker
// kill, operator stop: any stamp but the watchdog's) landed while the handoff
// was in flight. That decision is later than the token, so it parks instead and
// drops the token; the stale replacement must not start the direction.
//
// A stale finish (the intent has moved to a newer run) changes nothing: a steered
// direction must not be marked done by the turn it already replaced.
func (s *Store) SettleIntentForRun(intentID, runID, runStatus string, cancelCause ...string) (SettleOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok {
		return SettleOutcome{}, fmt.Errorf("意图 %s 不存在", intentID)
	}
	// RunID survives settlement and reopen as history. Recovery alone
	// can have both an empty ID and an unknown outcome for a running row.
	stale := SettleOutcome{Status: in.Status, Stale: true}
	if in.RunID != runID || (runID == "" && runStatus != "") {
		return stale, nil
	}
	yielded := runStatus == model.RunCanceled && len(cancelCause) > 0 &&
		(cancelCause[0] == model.CancelCauseOperatorWait || cancelCause[0] == model.CancelCauseActionWait) &&
		in.Wait != nil && in.Wait.RegisteredByRun == runID && in.StoppedBy == "" && in.StoppedReason == "" &&
		((cancelCause[0] == model.CancelCauseOperatorWait) == (in.Wait.Operator != nil)) &&
		((cancelCause[0] == model.CancelCauseActionWait) == (len(in.Wait.Actions) > 0))
	// A waiting row has already settled. A second finish may only collect
	// a newly satisfied wait belonging to this run; keep the stored receipt
	// and timestamp untouched if nothing changed.
	if in.Status == model.StatusWaiting {
		if runID == "" || (!yielded && runStatus != model.RunDone) ||
			in.Wait == nil || in.Wait.RegisteredByRun != runID || in.HandoffOperation != "" {
			return stale, nil
		}
	} else if in.Status != model.StatusRunning {
		return stale, nil
	}
	now := time.Now()
	if in.Status == model.StatusRunning {
		in.UpdatedAt = now
	}
	if in.HandoffOperation != "" {
		// A stop decision that landed while the handoff was still stopping the
		// old run is later than the handoff token. Park now instead of handing
		// the row back to the replacement owner: the stale request would claim
		// the pending row and clear the stop/park fields. A watchdog stamp is a
		// liveness stop, not a decision, so it keeps the old mapping.
		if runStatus == model.RunCanceled && in.StoppedBy != "" && in.StoppedBy != model.StopActorWatchdog {
			in.HandoffOperation, in.ClaimedBy = "", ""
			in.Status = model.StatusParked
			in.ParkReason = in.StoppedReason
			in.ParkedAt = &now
			in.Wait = nil
			if in.Attempts > 0 {
				in.Attempts--
			}
			if err := s.flush("intent"); err != nil {
				return SettleOutcome{}, err
			}
			return SettleOutcome{Status: in.Status}, nil
		}
		// Only the replacement owner may consume the old wait. The old run can
		// finish normally or be canceled while BeginHandoff is stopping it.
		in.Status, in.ClaimedBy = model.StatusPending, ""
		if runStatus == model.RunCanceled && in.Attempts > 0 {
			in.Attempts--
		}
		if err := s.flush("intent"); err != nil {
			return SettleOutcome{}, err
		}
		return SettleOutcome{Status: in.Status, Wait: detachWait(in.Wait)}, nil
	}
	if yielded {
		// The actual run stays canceled; only its business settlement follows
		// the normal yielded-turn path. A concurrent operator cancel that has
		// cleared the wait cannot accidentally be turned into success.
		runStatus = model.RunDone
	}
	switch runStatus {
	case model.RunDone:
		if in.Wait != nil && in.Wait.RegisteredByRun == runID {
			ready, results, _, reason := s.evaluateWaitLocked(in.Wait, now)
			if ready {
				in.UpdatedAt = now
				in.Status = model.StatusPending
				in.Wait.WakePending = true
				in.Wait.WakeReason = reason
				in.Wait.Results = results
				if err := s.flush("intent"); err != nil {
					return SettleOutcome{}, err
				}
				return SettleOutcome{Status: in.Status, Wake: true, Wait: detachWait(in.Wait)}, nil
			}
			if in.Status == model.StatusWaiting {
				return stale, nil
			}
			in.Status = model.StatusWaiting
			if err := s.flush("intent"); err != nil {
				return SettleOutcome{}, err
			}
			return SettleOutcome{Status: in.Status, Wait: detachWait(in.Wait)}, nil
		}
		in.Status = model.StatusDone
		in.StoppedBy, in.StoppedReason = "", ""
		in.Wait = nil
	case model.RunCanceled:
		in.Wait = nil
		cause := ""
		if len(cancelCause) > 0 {
			cause = cancelCause[0]
		}
		park := func() {
			in.Status = model.StatusParked
			in.ParkReason = in.StoppedReason
			in.ParkedAt = &now
			in.ClaimedBy = ""
		}
		switch {
		case in.StoppedBy != "" && in.StoppedBy != model.StopActorWatchdog:
			// Somebody decided to stop the direction before the run ended
			// (operator stop, kill worker): park it whatever cancelled the run.
			park()
		case in.StoppedBy != "":
			// A watchdog stamp (timeout / idle reap) is a liveness stop, not a
			// decision to park: keep it pending with the fields as written,
			// whatever cause the run carries. Only an explicit retry clears it.
			in.Status = model.StatusPending
			in.ClaimedBy = ""
		case model.CancelStopsIntent(cause):
			// A run-level cancel carrying an explicit stop cause with no
			// earlier stamp: derive the actor the cause can only come from.
			if in.StoppedBy == "" {
				in.StoppedBy = model.StopActorOperator
			}
			park()
		case cause == model.CancelCauseModelStall:
			// A liveness stop, not a decision: the direction waits in pending
			// for an explicit retry, and the watchdog owns the stamp.
			in.Status = model.StatusPending
			in.StoppedBy = model.StopActorWatchdog
			if in.StoppedReason == "" {
				in.StoppedReason = "模型空转：没有调用工具也没有结束本轮"
			}
		default:
			// Steer / pause / restart / handoff / action_wait and the rest
			// leave the row pending and untouched.
			in.Status = model.StatusPending
			in.ClaimedBy = ""
		}
		if in.Attempts > 0 {
			in.Attempts--
		}
	case model.RunFailed:
		in.Status = model.StatusPending
		in.StoppedBy = ""
		exitReason := ""
		if r, ok := s.runLocked(runID); ok {
			exitReason = strings.TrimSpace(r.ExitReason)
		}
		if exitReason == "" {
			exitReason = runStatus
		}
		in.StoppedReason = "运行失败：" + exitReason
		in.Wait = nil
	default:
		in.Status = model.StatusPending
		in.StoppedBy = ""
		in.StoppedReason = "运行状态未知：" + runStatus
		in.Wait = nil
	}
	if err := s.flush("intent"); err != nil {
		return SettleOutcome{}, err
	}
	return SettleOutcome{Status: in.Status}, nil
}

type WaitState struct {
	Ready   bool
	Reason  string
	Results []model.WaitResult
	Pending []string
}

// RegisterWait records a wait on one intent. If the condition is already
// satisfied (a child finished before the parent registered), it returns ready
// immediately and stores no wait: the parent's current turn can continue.
//
// Child results are collected while the same lock is held, so a concurrent
// finish cannot slip between "evaluate" and "record the wait".
func (s *Store) RegisterWait(intentID, runID string, wait model.Wait) (WaitState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if wait.Operator != nil {
		return WaitState{}, fmt.Errorf("%w：人工条件必须通过人工交接接口登记", ErrWaitInvalid)
	}
	in, ok := s.intentLocked(intentID)
	if !ok {
		return WaitState{}, fmt.Errorf("意图 %s 不存在", intentID)
	}
	if runID != "" && in.RunID != "" && in.RunID != runID {
		return WaitState{}, fmt.Errorf("%w：执行轮次已更换", ErrWaitInvalid)
	}
	switch in.Status {
	case model.StatusDone, model.StatusParked:
		return WaitState{}, fmt.Errorf("意图 %s 是 %s：不再等待", intentID, in.Status)
	}
	if len(wait.Actions) == 0 {
		return WaitState{}, fmt.Errorf("%w：请指定外部动作", ErrWaitInvalid)
	}
	if in.Wait != nil && in.Wait.Operator != nil {
		return WaitState{}, fmt.Errorf("%w：正在等待人工操作，不能覆盖", ErrWaitInvalid)
	}
	if wait.Mode == "" {
		wait.Mode = model.WaitAll
	}
	if wait.Mode != model.WaitAll && wait.Mode != model.WaitAny {
		return WaitState{}, fmt.Errorf("%w：mode 只能是 all 或 any", ErrWaitInvalid)
	}
	seen := map[string]bool{}
	for _, id := range wait.Actions {
		if id == "" || seen[id] {
			return WaitState{}, fmt.Errorf("%w：动作 id 为空或重复", ErrWaitInvalid)
		}
		seen[id] = true
		if _, ok := s.actionLocked(id); !ok {
			return WaitState{}, fmt.Errorf("%w：外部动作 %s 不存在", ErrWaitInvalid, id)
		}
	}
	now := time.Now()
	wait.RegisteredAt = now
	wait.RegisteredByRun = runID
	wait.WakePending = false
	wait.WakeReason = ""
	ready, results, pending, reason := s.evaluateWaitLocked(&wait, now)
	if ready {
		// The condition is already true. A running turn keeps running with the
		// results in hand; a waiting direction is put back on the queue. Drop a
		// wait from an earlier registration: otherwise the turn's finish would
		// later see it, wake the direction a second time, and duplicate the run.
		changed := in.Wait != nil
		in.Wait = nil
		if in.Status == model.StatusWaiting {
			in.Status = model.StatusPending
			changed = true
		}
		if changed {
			in.UpdatedAt = now
			if err := s.flush("intent"); err != nil {
				return WaitState{}, err
			}
		}
		return WaitState{Ready: true, Reason: reason, Results: results, Pending: pending}, nil
	}
	wait.Results = results
	in.Wait = detachWait(&wait)
	if in.Status == model.StatusPending {
		in.Status = model.StatusWaiting
	}
	in.UpdatedAt = now
	if err := s.flush("intent"); err != nil {
		return WaitState{}, err
	}
	return WaitState{Ready: false, Reason: reason, Results: results, Pending: pending}, nil
}

// EvaluateWait recomputes a stored wait without changing it. It is used when a
// child settles and when the watchdog checks deadlines.
func (s *Store) EvaluateWait(intentID string) (WaitState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	in, ok := s.intentLocked(intentID)
	if !ok || in.Wait == nil {
		return WaitState{}, false
	}
	ready, results, pending, reason := s.evaluateWaitLocked(in.Wait, time.Now())
	return WaitState{Ready: ready, Reason: reason, Results: results, Pending: pending}, true
}

// SatisfyWait marks a stored wait as ready to wake and records the structured
// results. It is called after a child settles.
func (s *Store) SatisfyWait(intentID string) (model.Intent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok || in.Wait == nil {
		return model.Intent{}, false, nil
	}
	ready, results, _, reason := s.evaluateWaitLocked(in.Wait, time.Now())
	if !ready {
		return detachIntent(*in), false, nil
	}
	wait := *in.Wait
	wait.WakePending = true
	wait.WakeReason = reason
	wait.Results = results
	in.Wait = detachWait(&wait)
	now := time.Now()
	in.UpdatedAt = now
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, false, err
	}
	return detachIntent(*in), true, nil
}

func (s *Store) intentLocked(id string) (*model.Intent, bool) {
	for i := range s.db.Intents {
		if s.db.Intents[i].ID == id {
			return &s.db.Intents[i], true
		}
	}
	return nil, false
}

// evaluateWaitLocked is the single definition of readiness. Caller holds s.mu.
func (s *Store) evaluateWaitLocked(w *model.Wait, now time.Time) (ready bool, results []model.WaitResult, pending []string, reason string) {
	if len(w.Actions) > 0 {
		return s.evaluateActionsLocked(w, now)
	}
	if w.Operator != nil {
		if w.Operator.Resolution == model.OperatorUnavailable {
			return w.Operator.CompletedAt != nil, nil, nil, "operator_unavailable"
		}
		return w.Operator.CompletedAt != nil, nil, nil, "operator_completed"
	}
	return false, nil, nil, ""
}
