package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrAutoRedispatchSkipped = errors.New("跳过自动重派")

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
	if in.Status == model.StatusParked {
		// A park is a later decision than any handoff token taken before it:
		// ParkIntentBy drops the token in the same write, and a token that
		// survived on the row (a ledger written by an older control plane, or
		// another stop writer) is still the stale request the park invalidated.
		// It must not start the direction — that would clear the park/stop fields
		// and erase who decided what. The explicit run/retry carries no token and
		// is itself a later decision, so it claims below and clears any leftover
		// token with the rest of the park/stop fields.
		if owner != "" {
			return model.Intent{}, model.Run{}, fmt.Errorf("%w：意图 %s 已停放，旧交接请求不能启动它", ErrHandoffConflict, id)
		}
	} else if !handoffOwnerMatches(in, owner) {
		return model.Intent{}, model.Run{}, ErrHandoffConflict
	}
	if in.Status != model.StatusPending && in.Status != model.StatusParked {
		return model.Intent{}, model.Run{}, fmt.Errorf("intent %s 无法认领（状态为 %s）", id, in.Status)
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
	//
	// WaitDelivery stays nil when the registered wait is not satisfied yet (and
	// no earlier delivery is pending): "still waiting" is a real state, not a
	// failed write, so archive/receipt bookkeeping must read the bound delivery
	// and not merely the intent's wait row.
	//
	// A delivery the previous holder never confirmed is owed to this claim. It
	// must not be replaced when a newer wait is also ready: the model would
	// never read the result the interrupted run was denied, and the old
	// delivery would stay marked unconfirmed on its run forever with nothing
	// that could ever settle it. Both results ride the one delivery this run
	// carries; the prompt renders both (readyWaitSection).
	var recovered *model.WaitDelivery
	if previous, ok := s.runLocked(previousRun); ok && previous.WaitDelivery != nil &&
		!previous.WaitDelivery.Settled() && previous.WaitDelivery.Wait != nil {
		recovered = previous.WaitDelivery
	}
	var delivery *model.WaitDelivery
	switch {
	case in.Wait != nil && in.Wait.WakePending && recovered != nil:
		wait := detachWait(in.Wait)
		carryWaitResults(wait, recovered.Wait)
		delivery = &model.WaitDelivery{
			Status:  model.WaitDeliveryReady,
			Wait:    wait,
			ReadyAt: &now,
		}
	case in.Wait != nil && in.Wait.WakePending:
		delivery = &model.WaitDelivery{
			Status:  model.WaitDeliveryReady,
			Wait:    detachWait(in.Wait),
			ReadyAt: &now,
		}
	case recovered != nil:
		wait := detachWait(recovered.Wait)
		wait.WakePending = true
		delivery = &model.WaitDelivery{
			Status:  model.WaitDeliveryReady,
			Wait:    wait,
			ReadyAt: &now,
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
	in.ClearDoneDeclared()
	in.Attempts++
	in.UpdatedAt = now
	run.ID, run.IntentID, run.Status = s.uniqueIDLocked("r"), id, model.RunRunning
	stampRunIdentity(&run)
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
	if delivery != nil {
		// The prompt builder reads the wait from this brief. A recovered delivery
		// is not in the intent's current wait row (the old claim cleared it), and
		// a delivery that carries an earlier result holds more than the current
		// row does: the claimed run gets exactly the results the interrupted one
		// was denied.
		brief.Wait = detachWait(delivery.Wait)
	}
	return brief, detachRun(run), nil
}

// carryWaitResults adds the results and the operator receipt of an earlier,
// still-unconfirmed delivery to the wait this claim binds. Results are the same
// wait-row vocabulary, so the prompt renders one external-action section;
// an operator receipt is kept as well, because readyWaitSection renders an
// operator handoff and action results together when a carried wait has both.
// Repeated action results (the same action already in the newer wait) are not
// duplicated: one action has one settled outcome.
func carryWaitResults(dst, carried *model.Wait) {
	if dst == nil || carried == nil {
		return
	}
	if dst.Operator == nil && carried.Operator != nil {
		dst.Operator = carried.Operator
	}
	seen := make(map[string]bool, len(dst.Results))
	for _, r := range dst.Results {
		seen[r.ActionID] = true
	}
	for _, r := range carried.Results {
		if seen[r.ActionID] {
			continue
		}
		seen[r.ActionID] = true
		dst.Results = append(dst.Results, r)
	}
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
