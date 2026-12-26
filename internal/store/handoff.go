package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrHandoffConflict = errors.New("交接冲突：版本已变化或意图正由另一项交接持有")

var ErrHandoffUnarchived = errors.New("交接缺少下发归档")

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
	for _, r := range s.db.Runs {
		if r.ID == h.FromRun {
			h.FromGeneration = r.Generation
			break
		}
	}
	h.ToGeneration = s.nextRunGenerationLocked(in.ID, in.Attempts)
	in.HandoffVersion = h.Version
	in.Handoff = &h
	if h.ToProfile != "" {
		in.Profile = h.ToProfile
	}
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
