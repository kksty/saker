package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

// FactUpdate describes one staged fact change. ExpectedClaimVersion guards
// against a concurrent assertion edit since planning (zero means no version
// guard).
type FactUpdate struct {
	ID                   string
	ExpectedClaimVersion uint64
	Validate             func(model.Fact) error
	Apply                func(*model.Fact)
}

// MigrationAudit is stored inside the ledger's memory payload, which is
// committed in the same SQLite transaction as the facts it describes.
type MigrationAudit struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	At      time.Time       `json:"at"`
	Payload json.RawMessage `json:"payload"`
}

// UpdateFactsAtomically applies every guard and callback to staged copies
// first, then writes all facts plus the optional audit record in one SQLite
// transaction. On any error the committed facts, history, indexes and memory
// remain as they were.
func (s *Store) UpdateFactsAtomically(updates []FactUpdate, audit *MigrationAudit) ([]model.Fact, error) {
	if s == nil {
		return nil, fmt.Errorf("store is nil")
	}
	if len(updates) == 0 && audit == nil {
		return []model.Fact{}, nil
	}
	s.mu.Lock()
	type stagedFact struct {
		index int
		fact  model.Fact
	}
	staged := make([]stagedFact, 0, len(updates))
	seen := make(map[string]bool, len(updates))
	for _, update := range updates {
		id := strings.TrimSpace(update.ID)
		if id == "" {
			s.mu.Unlock()
			return nil, fmt.Errorf("批量更新缺少事实 ID")
		}
		if seen[id] {
			s.mu.Unlock()
			return nil, fmt.Errorf("批量更新包含重复事实 %s", id)
		}
		seen[id] = true
		index := -1
		for i := range s.db.Facts {
			if s.db.Facts[i].ID == id {
				index = i
				break
			}
		}
		if index < 0 {
			s.mu.Unlock()
			return nil, fmt.Errorf("fact %s not found", id)
		}
		previous := s.db.Facts[index]
		if update.ExpectedClaimVersion > 0 && previous.ClaimVersion != update.ExpectedClaimVersion {
			s.mu.Unlock()
			return nil, fmt.Errorf("事实 %s 的 claim_version 已从 v%d 变为 v%d，请重新规划", id, update.ExpectedClaimVersion, previous.ClaimVersion)
		}
		if update.Validate != nil {
			if err := update.Validate(detachFact(previous)); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
		staged = append(staged, stagedFact{index: index, fact: applyFactChange(previous, update.Apply)})
	}
	for _, stagedFact := range staged {
		s.db.Facts[stagedFact.index] = detachFact(stagedFact.fact)
	}
	if audit != nil {
		// Avoid mutating the committed Memory pointer shared with the rollback
		// snapshot; the audit must disappear when the transaction rolls back.
		var memory Memory
		if s.db.Memory != nil {
			memory = *s.db.Memory
		}
		memory.MigrationAudits = append(append([]MigrationAudit(nil), memory.MigrationAudits...), cloneMigrationAudit(*audit))
		s.db.Memory = &memory
	}
	err := s.flush("fact")
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	out := make([]model.Fact, 0, len(staged))
	uris := make([][]string, 0, len(staged))
	for _, stagedFact := range staged {
		fact := detachFact(s.db.Facts[stagedFact.index])
		out = append(out, fact)
		uris = append(uris, s.evidenceURIsLocked(fact.EvidenceIDs))
	}
	hook := s.onFact
	s.mu.Unlock()
	if hook != nil {
		for i := range out {
			hook(out[i], uris[i])
		}
	}
	return out, nil
}

func cloneMigrationAudit(a MigrationAudit) MigrationAudit {
	a.Payload = append(json.RawMessage(nil), a.Payload...)
	return a
}

// MigrationAudits returns a copy of the migration audit trail persisted with
// the ledger's memory payload.
func (s *Store) MigrationAudits() []MigrationAudit {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil || len(s.db.Memory.MigrationAudits) == 0 {
		return nil
	}
	out := make([]MigrationAudit, 0, len(s.db.Memory.MigrationAudits))
	for _, audit := range s.db.Memory.MigrationAudits {
		out = append(out, cloneMigrationAudit(audit))
	}
	return out
}

// MigrationAuditByID finds one ledger-stored migration audit for re-export.
func (s *Store) MigrationAuditByID(id string) (MigrationAudit, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return MigrationAudit{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil {
		return MigrationAudit{}, false
	}
	for _, audit := range s.db.Memory.MigrationAudits {
		if audit.ID == id {
			return cloneMigrationAudit(audit), true
		}
	}
	return MigrationAudit{}, false
}
