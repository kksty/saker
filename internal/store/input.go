package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
)

// ErrRunInputFrozen means this run's input versions were already frozen by an
// earlier PrepareRunInput call and a later call would have changed them. The
// frozen row is never rewritten: a fact corrected after the freeze appears in
// the fact's history and as a current-row difference, not as a silent update of
// what the run read.
var ErrRunInputFrozen = errors.New("run input versions are already frozen")

// PrepareRunInput freezes the actual input and its versions together.
// Claiming a task happens earlier: observations can change during preparation.
//
// A mounted fact only has to exist to be frozen; its state is not judged here.
// Integrity gaps in evidence rows and unsettled fact sources are recorded in
// the returned gaps and never stop a dispatch.
//
// Three sets are frozen because they answer different questions later:
//   - PremiseVersions: the mounted facts this dispatch is based on (their
//     record revisions, used by the change views);
//   - PremiseClaimVersions: the assertion versions a reviewer would need to
//     reproduce a conclusion from this input;
//   - ContextFactVersions: the record revisions of the explicit references/pins
//     the task selected, so a later focus projection can tell which row
//     revisions were frozen. It does not store their claim versions and does
//     not cover facts the run reads later through tools; those remain
//     reconstructable from the fact history, not from this map.
//
// A repeat call is idempotent when the recorded versions are unchanged and
// returns ErrRunInputFrozen when the proposed freeze would differ. A run's
// frozen versions are never silently replaced by a later observation.
func (s *Store) PrepareRunInput(runID string, task model.Intent) (DB, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := -1
	for i, run := range s.db.Runs {
		if run.ID == runID && run.IntentID == task.ID && run.Status == model.RunRunning {
			index = i
			break
		}
	}
	if index < 0 {
		return DB{}, nil, fmt.Errorf("run is no longer active")
	}
	current, ok := s.intentLocked(task.ID)
	if !ok || current.RunID != runID || current.Status != model.StatusRunning {
		return DB{}, nil, fmt.Errorf("run no longer owns the intent")
	}
	// Invariant, not the gate: BeginHandoff refuses an unarchived source before
	// it stops the old run or writes a handoff snapshot, so this branch is only
	// reachable when a ledger was written around that gate. It still refuses —
	// degrading to "trust the current settings" is precisely how a summary
	// becomes a boundary — but a refusal here cannot be the operator's route,
	// because by now the direction already belongs to this run.
	if task.Handoff != nil && strings.TrimSpace(task.Handoff.FromRun) != "" {
		var src model.Run
		found := false
		for _, r := range s.db.Runs {
			if r.ID == task.Handoff.FromRun {
				src, found = r, true
				break
			}
		}
		if !found || strings.TrimSpace(src.BriefPath) == "" {
			return DB{}, nil, fmt.Errorf("%w：被替换的 run %s 没有 brief_path，无法在看不到原文的情况下接手；先重新下发该意图生成归档，再交接",
				ErrHandoffUnarchived, task.Handoff.FromRun)
		}
	}
	versions := make(map[string]uint64, len(task.FromFactIDs))
	claims := make(map[string]uint64, len(task.FromFactIDs))
	var gaps []string
	for _, id := range task.FromFactIDs {
		r, ok := s.records[recordKey("fact", id)]
		if !ok {
			return DB{}, nil, fmt.Errorf("premise %s is missing", id)
		}
		f := r.value.(model.Fact)
		// A premise written by a direction that has not settled can still be
		// corrected under the direction that cites it. Refusing it blocked the
		// real-time relay: the next round could only mount older facts and the
		// fresh ones travelled through the commander's transcription. The freeze
		// below already pins the assertion version, and a later correction is
		// surfaced as premise_changed — so the dispatch carries forward and the
		// state is recorded as a gap, not treated as a veto.
		if owner := s.PremiseOwnerStillLive(f, task.ID); owner != "" {
			gaps = append(gaps, fmt.Sprintf("前提 %s：%s", id, UnsettledPremiseSourceReason(owner, f.ClaimVersion)))
		}
		// A registered original that is gone or cannot back the claim is an
		// integrity gap in the record. It is recorded, not turned into a veto:
		// the direction may still be tested while the evidence chain is thin.
		for _, eid := range f.EvidenceIDs {
			var row model.Evidence
			found := false
			for _, e := range s.db.Evidence {
				if e.ID == eid {
					row, found = e, true
					break
				}
			}
			if !found {
				gaps = append(gaps, fmt.Sprintf("前提 %s 的原件 %s 不在账本里", id, eid))
				continue
			}
			if !EvidenceVerifiable(row) {
				gaps = append(gaps, fmt.Sprintf("前提 %s 的原件 %s 没有保全摘要", id, eid))
			}
		}
		versions[id] = r.version
		claims[id] = f.ClaimVersion
	}
	// References and pins are context, not prerequisites: a row that vanished
	// (or an id the caller mistyped) must not block the dispatch. It is simply
	// absent from the frozen set, and the focus projection reports it missing.
	contextVersions := make(map[string]uint64, len(task.ContextFactIDs)+len(task.PinnedFactIDs))
	for _, id := range append(append([]string(nil), task.ContextFactIDs...), task.PinnedFactIDs...) {
		if r, ok := s.records[recordKey("fact", id)]; ok {
			contextVersions[id] = r.version
		}
	}
	// A second preparation may repeat the same freeze, but it must not replace
	// what the first call recorded. Comparing all three proposed maps also
	// catches a fact corrected between calls (its record/claim version moved)
	// and a changed premise/context key set.
	if len(s.db.Runs[index].PremiseClaimVersions) > 0 || len(s.db.Runs[index].ContextFactVersions) > 0 {
		run := s.db.Runs[index]
		if !sameVersionSet(run.PremiseVersions, versions) ||
			!sameVersionSet(run.PremiseClaimVersions, claims) ||
			!sameVersionSet(run.ContextFactVersions, contextVersions) {
			return DB{}, nil, fmt.Errorf("%w：run %s 的冻结输入版本与本次拟冻结值不同，拒绝覆盖；后来发生的更正只进入事实历史与当前行，不改写这次运行读到的版本", ErrRunInputFrozen, runID)
		}
		db := s.db.clone()
		freezeIntentSelection(&db, task)
		return db, gaps, nil
	}
	s.db.Runs[index].PremiseVersions = versions
	s.db.Runs[index].PremiseClaimVersions = claims
	s.db.Runs[index].ContextFactVersions = contextVersions
	if err := s.flush("run"); err != nil {
		return DB{}, nil, err
	}
	db := s.db.clone()
	freezeIntentSelection(&db, task)
	return db, gaps, nil
}

// freezeIntentSelection copies the selection lists the version maps were taken
// from onto the snapshot, so prompt/focus builders read the same lists even if
// the live intent row changes while preparing. The selected IDs are already
// frozen by the run's version maps; this only makes the snapshot coherent.
func freezeIntentSelection(db *DB, task model.Intent) {
	for i := range db.Intents {
		if db.Intents[i].ID != task.ID {
			continue
		}
		db.Intents[i].FromFactIDs = append([]string(nil), task.FromFactIDs...)
		db.Intents[i].ContextFactIDs = append([]string(nil), task.ContextFactIDs...)
		db.Intents[i].PinnedFactIDs = append([]string(nil), task.PinnedFactIDs...)
		db.Intents[i].InterestEntityRefs = append([]string(nil), task.InterestEntityRefs...)
	}
}

func sameVersionSet(a, b map[string]uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for id, version := range a {
		if b[id] != version {
			return false
		}
	}
	return true
}

// UnsettledPremiseSourceReason explains the same source state at readiness
// and at input freeze. It is a reminder, not a refusal: the premise is frozen
// at its current assertion version, a later correction surfaces as
// premise_changed, and the reader re-reads it by id.
func UnsettledPremiseSourceReason(owner string, claimVersion uint64) string {
	return fmt.Sprintf("来源 %s 还没收口，按当前断言 v%d 冻结；来源之后更正时会出现 premise_changed，按 id 重读", owner, claimVersion)
}

// premiseOwnerStillLive names the run or direction that still owns this fact and
// has not settled. Settlement is what makes an assertion stable enough to be a
// necessary premise; while the producer is still running (or its direction is
// waiting on children) the row may be corrected, and a downstream that mounted
// it would point at a version that can change underneath. A fact with no source
// run falls back to its direction; the dispatching direction itself is exempt so
// a retry/continue can cite what its own earlier run produced.
func (s *Store) PremiseOwnerStillLive(f model.Fact, selfIntent string) string {
	// The dispatching direction may cite what its own earlier run produced:
	// an intent has one run at a time, so its own facts are its own material.
	if f.IntentID != "" && f.IntentID == selfIntent {
		return ""
	}
	// Both checks run: a multi-round direction can have a settled first run
	// while its second run is live, and citing the first run's fact is exactly
	// the case the rule is about. Checking only the run let that through.
	if f.SourceRunID != "" {
		for _, r := range s.db.Runs {
			if r.ID == f.SourceRunID && r.Status == model.RunRunning {
				return "run " + r.ID
			}
		}
	}
	if f.IntentID == "" {
		return ""
	}
	for _, i := range s.db.Intents {
		if i.ID != f.IntentID {
			continue
		}
		switch i.Status {
		case model.StatusRunning, model.StatusWaiting:
			return "意图 " + i.ID
		}
	}
	return ""
}
