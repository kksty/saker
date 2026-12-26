package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrRunNotCurrent = errors.New("当前 run 已不再持有该意图，不能用旧代次写入")

type RunWriteGuard struct {
	IntentID   string
	RunID      string
	Generation int
}

func (s *Store) runOwnsLocked(g RunWriteGuard) bool {
	in, ok := s.intentLocked(g.IntentID)
	if !ok || in.Status != model.StatusRunning || in.RunID != g.RunID {
		return false
	}
	for _, run := range s.db.Runs {
		if run.ID == g.RunID {
			return run.IntentID == g.IntentID && run.Status == model.RunRunning && run.Generation == g.Generation
		}
	}
	return false
}

func (s *Store) RunOwns(g RunWriteGuard) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runOwnsLocked(g)
}

func (s *Store) AddFactIfRunCurrent(g RunWriteGuard, f model.Fact) (model.Fact, error) {
	s.mu.Lock()
	if !s.runOwnsLocked(g) {
		s.mu.Unlock()
		return model.Fact{}, ErrRunNotCurrent
	}
	f = detachFact(f)
	f.Withheld, f.SummaryTruncated = nil, false
	f.ID = s.uniqueIDLocked("f")
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	if f.DeclaredConfidence == "" {
		f.ConfidenceSource = ""
	} else if f.ConfidenceSource == "" {
		f.ConfidenceSource = model.ValueSourceDeclared
	}
	if f.Proof == "" {
		f.ProofSource = ""
	} else if f.ProofSource == "" {
		f.ProofSource = model.ValueSourceDeclared
	}
	f.RetractedAt, f.RetractedBy, f.RetractedRunID = nil, "", ""
	f.RetractionReason, f.RetractedClaimVersion = "", 0
	f.ClaimEnteredAt = nil
	f.ClaimVersion, f.ClaimHash = 1, claimHash(f)
	s.db.Facts = append(s.db.Facts, f)
	err := s.flush("fact")
	hook := s.onFact
	uris := s.evidenceURIsLocked(f.EvidenceIDs)
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(f, uris)
	}
	return detachFact(f), err
}

func (s *Store) UpdateFactIfRunCurrent(id string, g RunWriteGuard, fn func(*model.Fact)) (model.Fact, error) {
	s.mu.Lock()
	if !s.runOwnsLocked(g) {
		s.mu.Unlock()
		return model.Fact{}, ErrRunNotCurrent
	}
	var out model.Fact
	index := -1
	for i := range s.db.Facts {
		if s.db.Facts[i].ID != id {
			continue
		}
		previous := s.db.Facts[i]
		s.db.Facts[i] = detachFact(previous)
		fn(&s.db.Facts[i])
		row := &s.db.Facts[i]
		row.Withheld, row.SummaryTruncated = nil, false
		if row.DeclaredConfidence != previous.DeclaredConfidence {
			if row.DeclaredConfidence == "" {
				row.ConfidenceSource = ""
			} else if row.ConfidenceSource == previous.ConfidenceSource {
				row.ConfidenceSource = model.ValueSourceDeclared
			}
		}
		if row.Proof != previous.Proof {
			if row.Proof == "" {
				row.ProofSource = ""
			} else if row.ProofSource == previous.ProofSource {
				row.ProofSource = model.ValueSourceDeclared
			}
		}
		row.ClaimEnteredAt = previous.ClaimEnteredAt
		row.ClaimHash = claimHash(*row)
		if row.ClaimHash != previous.ClaimHash {
			row.ClaimVersion = previous.ClaimVersion + 1
			row.RetractedAt, row.RetractedBy, row.RetractedRunID = nil, "", ""
			row.RetractionReason, row.RetractedClaimVersion = "", 0
		} else {
			row.ClaimVersion = previous.ClaimVersion
		}
		s.db.Facts[i] = detachFact(s.db.Facts[i])
		out = detachFact(s.db.Facts[i])
		index = i
		break
	}
	if index < 0 {
		s.mu.Unlock()
		return model.Fact{}, fmt.Errorf("fact %s not found", id)
	}
	err := s.flush("fact")
	if err == nil {
		out = detachFact(s.db.Facts[index])
	}
	hook := s.onFact
	uris := s.evidenceURIsLocked(out.EvidenceIDs)
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(out, uris)
	}
	return out, err
}

func (s *Store) AddEvidenceIfRunCurrent(g RunWriteGuard, e model.Evidence) (model.Evidence, error) {
	e, err := normalizeEvidence(e)
	if err != nil {
		return model.Evidence{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.runOwnsLocked(g) {
		return model.Evidence{}, ErrRunNotCurrent
	}
	if e.Digest != "" && e.IntentID != "" {
		for _, old := range s.db.Evidence {
			if old.IntentID == e.IntentID && old.URI == e.URI && old.Digest == e.Digest &&
				old.SourceURI == e.SourceURI && old.From == e.From && old.Name == e.Name && old.Mime == e.Mime && old.Size == e.Size &&
				old.Conditions.Equal(e.Conditions) {
				return old, nil
			}
		}
	}
	e.ID = s.uniqueIDLocked("e")
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	s.db.Evidence = append(s.db.Evidence, e)
	return e, s.flush("evidence")
}
