package store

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
	Stale  bool
}

func (s *Store) SettleIntentForRun(intentID, runID, runStatus string, cancelCause ...string) (SettleOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok {
		return SettleOutcome{}, fmt.Errorf("意图 %s 不存在", intentID)
	}
	stale := SettleOutcome{Status: in.Status, Stale: true}
	if in.RunID != runID || (runID == "" && runStatus != "") {
		return stale, nil
	}
	yielded := runStatus == model.RunCanceled && len(cancelCause) > 0 &&
		(cancelCause[0] == model.CancelCauseOperatorWait || cancelCause[0] == model.CancelCauseActionWait) &&
		in.Wait != nil && in.Wait.RegisteredByRun == runID && in.StoppedBy == "" && in.StoppedReason == "" &&
		((cancelCause[0] == model.CancelCauseOperatorWait) == (in.Wait.Operator != nil)) &&
		((cancelCause[0] == model.CancelCauseActionWait) == (len(in.Wait.Actions) > 0))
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
			park()
		case in.StoppedBy != "":
			in.Status = model.StatusPending
			in.ClaimedBy = ""
		case model.CancelStopsIntent(cause):
			if in.StoppedBy == "" {
				in.StoppedBy = model.StopActorOperator
			}
			park()
		case cause == model.CancelCauseModelStall:
			in.Status = model.StatusPending
			in.StoppedBy = model.StopActorWatchdog
			if in.StoppedReason == "" {
				in.StoppedReason = "模型空转：没有调用工具也没有结束本轮"
			}
		default:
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
