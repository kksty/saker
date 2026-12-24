package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
)

var ErrRunInputFrozen = errors.New("run input versions are already frozen")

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
		if owner := s.PremiseOwnerStillLive(f, task.ID); owner != "" {
			gaps = append(gaps, fmt.Sprintf("前提 %s：%s", id, UnsettledPremiseSourceReason(owner, f.ClaimVersion)))
		}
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
	contextVersions := make(map[string]uint64, len(task.ContextFactIDs)+len(task.PinnedFactIDs))
	for _, id := range append(append([]string(nil), task.ContextFactIDs...), task.PinnedFactIDs...) {
		if r, ok := s.records[recordKey("fact", id)]; ok {
			contextVersions[id] = r.version
		}
	}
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

func UnsettledPremiseSourceReason(owner string, claimVersion uint64) string {
	return fmt.Sprintf("来源 %s 还没收口，按当前断言 v%d 冻结；来源之后更正时会出现 premise_changed，按 id 重读", owner, claimVersion)
}

func (s *Store) PremiseOwnerStillLive(f model.Fact, selfIntent string) string {
	if f.IntentID != "" && f.IntentID == selfIntent {
		return ""
	}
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
