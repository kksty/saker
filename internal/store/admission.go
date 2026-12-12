package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrAutoRedispatchSkipped = errors.New("跳过自动重派")

// ErrOperatorStopped is the claim refusal for a direction the operator stopped.
// The rule lives here, under the same lock that clears the stop fields, because
// a check in front of the claim is a check the stop can land behind: the caller
// saw an empty StoppedBy, the operator parked the row, and the claim then
// cleared the decision. The claimant is the run's StartedBy (empty for the
// scheduler, the participant id, "commander" or "operator" for the faces); only
// the operator's own start may clear the operator's stop.
var ErrOperatorStopped = errors.New("意图已由操作员停止")

// StartIntentRun commits ownership, generation, run and wait transfer together.
// A failed write leaves neither a claimed intent nor an orphan running row.
func (s *Store) StartIntentRun(id, node, owner string, run model.Run) (model.Intent, model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	brief, created, err := s.startIntentRunLocked(id, node, owner, run)
	if err != nil {
		return model.Intent{}, model.Run{}, err
	}
	if err := s.flush("intent", "run"); err != nil {
		return model.Intent{}, model.Run{}, err
	}
	return brief, created, nil
}

// startIntentRunLocked is the one claim implementation. Caller holds the write
// lock and owns the flush.
func (s *Store) startIntentRunLocked(id, node, owner string, run model.Run) (model.Intent, model.Run, error) {
	in, ok := s.intentLocked(id)
	if !ok {
		return model.Intent{}, model.Run{}, fmt.Errorf("intent %s 不存在", id)
	}
	if !handoffOwnerMatches(in, owner) {
		return model.Intent{}, model.Run{}, ErrHandoffConflict
	}
	if in.Status != model.StatusPending && in.Status != model.StatusParked {
		return model.Intent{}, model.Run{}, fmt.Errorf("intent %s 不能起跑（状态为 %s）", id, in.Status)
	}
	if previous := run.AutoRedispatchedFrom; previous != "" {
		if in.RunID != previous || in.Status != model.StatusPending || in.StoppedBy != "" || in.StoppedReason != "" || in.Wait != nil {
			return model.Intent{}, model.Run{}, fmt.Errorf("%w：运行 %s 的意图状态或归属已改变", ErrAutoRedispatchSkipped, previous)
		}
		for _, action := range s.db.Actions {
			if action.RunID == previous && (action.State == model.ActionStarted || action.State == model.ActionUnknown) {
				return model.Intent{}, model.Run{}, fmt.Errorf("%w：外部动作 %s 的结果尚未确认", ErrAutoRedispatchSkipped, action.ID)
			}
		}
	}
	// The operator's stop is a decision: a claim by anyone else must not clear
	// it. This is the one place the rule is enforced — the API handlers keep
	// their early read for a clean refusal, but the stop can land between that
	// read and this write.
	if in.StoppedBy == model.StopActorOperator && run.StartedBy != model.StopActorOperator {
		return model.Intent{}, model.Run{}, fmt.Errorf("%w：请让操作员重试，或先发 operator request 说明为什么需要再跑", ErrOperatorStopped)
	}
	now := time.Now()
	previousRun := in.RunID
	if in.Wait != nil {
		ready, results, _, reason := s.evaluateWaitLocked(in.Wait, now)
		if ready {
			in.Wait.WakePending, in.Wait.Results, in.Wait.WakeReason = true, results, reason
		}
	}
	// A satisfied wait is consumed by this claim. Its results must ride the run
	// row, not only the in-memory brief: a crash after this transaction but
	// before the executor receives the prompt otherwise loses the reason this
	// run exists. An earlier run that never confirmed receipt hands its
	// delivery forward here, so recovery redelivers the same result without
	// replaying the external action.
	var delivery *model.WaitDelivery
	if in.Wait != nil && in.Wait.WakePending {
		delivery = &model.WaitDelivery{
			Status:  model.WaitDeliveryReady,
			Wait:    detachWait(in.Wait),
			ReadyAt: &now,
		}
	} else if previous, ok := s.runLocked(previousRun); ok && previous.WaitDelivery != nil && !previous.WaitDelivery.Settled() {
		if previous.WaitDelivery.Wait != nil {
			wait := detachWait(previous.WaitDelivery.Wait)
			wait.WakePending = true
			delivery = &model.WaitDelivery{
				Status:  model.WaitDeliveryReady,
				Wait:    wait,
				ReadyAt: &now,
			}
		}
	}
	previousWait := detachWait(in.Wait)
	in.Status, in.ClaimedBy, in.Node = model.StatusRunning, node, node
	in.StoppedBy, in.StoppedReason, in.HandoffOperation = "", "", ""
	// A claim from parked is a decision to run the direction again, so the
	// recorded park is history now; a claim also clears the stop fields, which
	// is what makes an explicit run/retry the only way past a stop.
	in.ParkReason, in.ParkedPremiseFactIDs = "", nil
	in.ParkedPremiseClaims, in.ParkedAt = nil, nil
	// The start answers every slot request on this direction.
	in.SlotWaiters = nil
	in.ClearDoneDeclared()
	in.Attempts++
	in.UpdatedAt = now
	run.ID, run.IntentID, run.Status = s.uniqueIDLocked("r"), id, model.RunRunning
	run.StartedAt, run.Generation = now, in.Attempts
	// Stamp the plan version in the same transaction as the claim, so an edit
	// racing this dispatch cannot make the run claim text it never read.
	run.IntentVersion = in.EditVersion
	run.PremiseVersions = map[string]uint64{}
	for _, id := range in.FromFactIDs {
		run.PremiseVersions[id] = s.records[recordKey("fact", id)].version
	}
	run.WaitDelivery = delivery
	in.RunID = run.ID
	if in.Wait != nil {
		if in.Wait.WakePending {
			in.Wait = nil
		} else {
			in.Wait.RegisteredByRun = run.ID
		}
	}
	s.db.Runs = append(s.db.Runs, run)
	// Dispatch builds retry history from the previous holder, while the ledger
	// already points at the new run for concurrent API calls and settlement.
	brief := detachIntent(*in)
	brief.RunID = previousRun
	brief.Wait = previousWait
	if brief.Wait == nil && delivery != nil {
		// A recovered delivery is not in the intent's current wait row (the old
		// claim cleared it). The prompt builder reads it from this brief, so the
		// recovered run gets exactly the result the interrupted one was denied.
		brief.Wait = detachWait(delivery.Wait)
	}
	return brief, detachRun(run), nil
}

// MarkWaitDelivery advances one run's delivery node. Ready -> archived ->
// received is monotonic; repeating a node is a no-op so a retried archive or a
// duplicate first event cannot rewrite the observed timestamp.
func (s *Store) MarkWaitDelivery(runID, status, briefPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != runID {
			continue
		}
		if r.WaitDelivery == nil {
			return fmt.Errorf("run %s 没有待交付的等待结果", runID)
		}
		d := r.WaitDelivery
		switch status {
		case model.WaitDeliveryReady:
			return nil
		case model.WaitDeliveryArchived:
			if d.Status == model.WaitDeliveryArchived || d.Status == model.WaitDeliveryReceived {
				return nil
			}
			if d.Status != model.WaitDeliveryReady {
				return fmt.Errorf("run %s 的等待结果状态为 %q，不能归档", runID, d.Status)
			}
			now := time.Now()
			d.Status = model.WaitDeliveryArchived
			d.BriefPath = briefPath
			d.ArchivedAt = &now
		case model.WaitDeliveryReceived:
			if d.Status == model.WaitDeliveryReceived {
				return nil
			}
			if d.Status != model.WaitDeliveryArchived && d.Status != model.WaitDeliveryReady {
				return fmt.Errorf("run %s 的等待结果状态为 %q，不能标记已收到", runID, d.Status)
			}
			now := time.Now()
			d.Status = model.WaitDeliveryReceived
			d.ReceivedAt = &now
		default:
			return fmt.Errorf("未知的等待结果状态 %q", status)
		}
		return s.flushNoRev("run")
	}
	return fmt.Errorf("run %s not found", runID)
}

// runLocked returns one detached run. Caller holds s.mu.
func (s *Store) runLocked(id string) (model.Run, bool) {
	for i := range s.db.Runs {
		if s.db.Runs[i].ID == id {
			return detachRun(s.db.Runs[i]), true
		}
	}
	return model.Run{}, false
}
