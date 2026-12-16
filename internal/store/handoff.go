package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrHandoffConflict = errors.New("交接冲突：版本已变化或意图正由另一项交接持有")

// ErrHandoffUnarchived refuses a handoff whose source run never archived what it
// was told. It is raised at the gate, not at dispatch: see BeginHandoff.
var ErrHandoffUnarchived = errors.New("交接缺少下发归档")

// BeginHandoff is the handoff gate: it validates the optimistic-concurrency
// version and claims the intent for the replacement session in one store lock.
// A stale expectedVersion returns ErrHandoffConflict without touching any field,
// so a retried/raced request never cancels a run or clears a wait first.
//
// HandoffOperation is set here and owned by the caller until StartIntentRun
// commits the new run or the handoff aborts (ReleaseHandoff). Between those
// points pump must not restart the direction: the old run is being stopped and
// a "pending" state there would look like fresh work. Automatic paths skip a
// direction with a handoff operation; the in-memory reservation on the API
// server covers the same window inside one process.
func (s *Store) BeginHandoff(intentID string, expectedVersion int) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok {
		return model.Intent{}, fmt.Errorf("意图 %s 不存在", intentID)
	}
	if in.HandoffOperation != "" || in.HandoffVersion != expectedVersion {
		return model.Intent{}, fmt.Errorf("%w：期望 %d，当前 %d", ErrHandoffConflict, expectedVersion, in.HandoffVersion)
	}
	switch in.Status {
	case model.StatusPending, model.StatusRunning, model.StatusWaiting:
	default:
		return model.Intent{}, fmt.Errorf("意图已结束（%s）：先 retry/reopen，再交接", in.Status)
	}
	// The replacement may only read what the run it replaces was actually told.
	// This check belongs here, before the old run is stopped and before any
	// handoff snapshot is written: a refusal at dispatch time has already moved
	// the direction to the replacement run, so it can only fail that run — and
	// because the snapshot stays on the intent, every later retry hits the same
	// wall. Refusing at the gate leaves the direction exactly where it was, so
	// "retry this direction to produce the archive, then hand off" is a route
	// that actually exists.
	if src := in.RunID; src != "" {
		var current model.Run
		found := false
		for _, r := range s.db.Runs {
			if r.ID == src {
				current, found = r, true
				break
			}
		}
		if !found || strings.TrimSpace(current.BriefPath) == "" {
			return model.Intent{}, fmt.Errorf("%w：被替换的 run %s 没有 brief_path，无法在看不到原文的情况下接手；先重新下发该意图生成归档，再交接",
				ErrHandoffUnarchived, src)
		}
	}

	in.HandoffOperation = s.uniqueIDLocked("handoff")
	in.UpdatedAt = time.Now()
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, err
	}
	return detachIntent(*in), nil
}

// ReleaseHandoff aborts an in-flight handoff before it writes a snapshot: the
// HandoffOperation taken by BeginHandoff is dropped so the direction can be
// scheduled again. Only the operation that took it may release it. An explicit
// stop or completion keeps its status and stop fields.
func (s *Store) ReleaseHandoff(intentID, reason string, owner ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok {
		return fmt.Errorf("意图 %s 不存在", intentID)
	}
	if in.HandoffOperation == "" || !handoffOwnerMatches(in, firstOwner(owner)) {
		return ErrHandoffConflict
	}
	in.HandoffOperation = ""
	in.UpdatedAt = time.Now()
	return s.flush("intent")
}

// SaveHandoff records one replacement snapshot with optimistic concurrency.
// expectedVersion is the HandoffVersion the caller saw; a mismatch means another
// turn already handed the direction over, and the stale caller must not overwrite
// it (nor start a second replacement session).
//
// HandoffOperation is deliberately not cleared here: the handoff owner set it
// in BeginHandoff, and only a successful claim of the replacement run may
// release it. Clearing it here would reopen the exact window pump raced
// through.
func (s *Store) SaveHandoff(intentID string, expectedVersion int, h model.Handoff, owner ...string) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(intentID)
	if !ok {
		return model.Intent{}, fmt.Errorf("意图 %s 不存在", intentID)
	}
	if in.HandoffOperation == "" || !handoffOwnerMatches(in, firstOwner(owner)) || in.HandoffVersion != expectedVersion || model.Settled(in.Status) {
		return model.Intent{}, fmt.Errorf("%w：期望 %d，当前 %d", ErrHandoffConflict, expectedVersion, in.HandoffVersion)
	}
	now := time.Now()
	// Freeze the references and their proof locations in the same transaction
	// as the handoff. An ID alone must not silently acquire a later claim.
	h.FactVersions, h.FactClaimVersions = map[string]uint64{}, map[string]uint64{}
	h.Evidence = nil
	seenEvidence := map[string]bool{}
	for _, id := range h.Facts {
		r, ok := s.records[recordKey("fact", id)]
		if !ok {
			return model.Intent{}, fmt.Errorf("%w：事实 %s 不存在", ErrHandoffConflict, id)
		}
		f := r.value.(model.Fact)
		if f.Unusable() {
			return model.Intent{}, fmt.Errorf("%w：事实 %s 已撤回或已否定", ErrHandoffConflict, id)
		}
		h.FactVersions[id], h.FactClaimVersions[id] = r.version, f.ClaimVersion
		for _, uri := range s.evidenceURIsLocked(f.EvidenceIDs) {
			if !seenEvidence[uri] {
				h.Evidence = append(h.Evidence, uri)
				seenEvidence[uri] = true
			}
		}
	}
	// Capture the latest receipt under the ownership lock, including a response
	// that arrived while the API was gathering facts for the snapshot.
	if in.Wait != nil {
		ready, results, _, reason := s.evaluateWaitLocked(in.Wait, now)
		in.Wait.WakePending, in.Wait.Results, in.Wait.WakeReason = ready, results, reason
	}
	h.Wait = detachWait(in.Wait)
	h.ID = s.uniqueIDLocked("h")
	h.Version = in.HandoffVersion + 1
	h.CreatedAt = now
	if h.FromRun == "" {
		h.FromRun = in.RunID
	}
	h.FromProfile = in.Profile
	h.FromGeneration = in.Attempts
	in.HandoffVersion = h.Version
	in.Handoff = &h
	if h.ToProfile != "" {
		in.Profile = h.ToProfile
	}
	// The replacement run starts from pending; a waiting direction keeps its Wait
	// (and active children) and rebinds it to the new run after the claim.
	in.Status = model.StatusPending
	in.ClaimedBy = ""
	in.UpdatedAt = now
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, err
	}
	return detachIntent(*in), nil
}

func firstOwner(owner []string) string {
	if len(owner) > 0 {
		return owner[0]
	}
	return ""
}

func handoffOwnerMatches(in *model.Intent, owner string) bool {
	return in.HandoffOperation == owner
}

// New persisted delivery/ownership states require an explicit opt-in backup.
// Opening an old ledger alone never rewrites it.

// RecoverHandoffs settles replacements a dead process left mid-flight as
// parked, watchdog-stamped. Restarting a partially replaced session
// automatically could duplicate work, so the direction waits for an explicit
// reopen.
//
// A direction that is already parked was parked by a later decision: a park
// that landed while the handoff was in flight is the operator's (or the
// commander's) call, and recovery must not rewrite its actor, reason, time or
// saved snapshot into a watchdog stop. The stale token is still dropped so an
// explicit reopen/retry can dispatch again.
func (s *Store) RecoverHandoffs() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var affected, keptParks []string
	now := time.Now()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.HandoffOperation == "" {
			continue
		}
		if in.Status == model.StatusParked {
			keptParks = append(keptParks, in.ID)
			in.HandoffOperation, in.ClaimedBy = "", ""
			in.UpdatedAt = now
			continue
		}
		affected = append(affected, in.ID+"（"+in.HandoffOperation+"）")
		in.HandoffOperation, in.ClaimedBy = "", ""
		in.Status = model.StatusParked
		in.StoppedBy = model.StopActorWatchdog
		in.StoppedReason = "进程重启时交接未完成"
		in.ParkReason = in.StoppedReason
		in.ParkedAt = &now
		in.Wait = nil
		in.UpdatedAt = now
	}
	if len(affected)+len(keptParks) > 0 {
		if err := s.flush("intent"); err != nil {
			return fmt.Errorf("意图及交接操作 %v（保留的停放 %v）：%w", affected, keptParks, err)
		}
	}
	return nil
}
