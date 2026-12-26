package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrAutoRedispatchSkipped = errors.New("跳过自动重派")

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

func (s *Store) startIntentRunLocked(id, node, owner string, run model.Run) (model.Intent, model.Run, error) {
	in, ok := s.intentLocked(id)
	if !ok {
		return model.Intent{}, model.Run{}, fmt.Errorf("intent %s 不存在", id)
	}
	if in.Status == model.StatusParked {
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
	generation := s.nextRunGenerationLocked(id, in.Attempts)
	now := time.Now()
	previousRun := in.RunID
	if in.Wait != nil {
		ready, results, _, reason := s.evaluateWaitLocked(in.Wait, now)
		if ready {
			in.Wait.WakePending, in.Wait.Results, in.Wait.WakeReason = true, results, reason
		}
	}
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
	in.ParkReason, in.ParkedPremiseFactIDs = "", nil
	in.ParkedPremiseClaims, in.ParkedAt = nil, nil
	in.ClearDoneDeclared()
	in.Attempts++
	in.UpdatedAt = now
	run.ID, run.IntentID, run.Status = s.uniqueIDLocked("r"), id, model.RunRunning
	stampRunIdentity(&run)
	run.StartedAt, run.Generation = now, generation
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
	brief := detachIntent(*in)
	brief.RunID = previousRun
	brief.Wait = previousWait
	if delivery != nil {
		brief.Wait = detachWait(delivery.Wait)
	}
	return brief, detachRun(run), nil
}

func (s *Store) nextRunGenerationLocked(intentID string, attempts int) int {
	next := attempts
	for _, run := range s.db.Runs {
		if run.IntentID == intentID && run.Generation > next {
			next = run.Generation
		}
	}
	return next + 1
}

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

func (s *Store) runLocked(id string) (model.Run, bool) {
	for i := range s.db.Runs {
		if s.db.Runs[i].ID == id {
			return detachRun(s.db.Runs[i]), true
		}
	}
	return model.Run{}, false
}
