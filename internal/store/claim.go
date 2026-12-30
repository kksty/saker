package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrReviewConflict = errors.New("复核依据的断言版本已变化：旧结论不能落到新版本上")

func claimHash(f model.Fact) string {
	tags, evidence, refs := slices.Clone(f.Tags), slices.Clone(f.EvidenceIDs), slices.Clone(f.Refs)
	slices.Sort(tags)
	slices.Sort(evidence)
	slices.SortFunc(refs, func(a, b model.Ref) int {
		if a.Scheme != b.Scheme {
			return strings.Compare(a.Scheme, b.Scheme)
		}
		return strings.Compare(a.Locator, b.Locator)
	})
	premises := model.CanonicalPremises(f.Premises)
	base := f.DeclaredConfidence
	raw, _ := json.Marshal(struct {
		Kind, Entity, Summary, Doc, Confidence, Proof, Context string
		Tags, Evidence                                         []string
		Refs                                                   []model.Ref
		ObservedAt                                             any
		Scope                                                  *model.FactScope `json:"applies_to,omitempty"`
		ClaimForm                                              string           `json:"claim_form,omitempty"`
		EffectiveAt                                            *time.Time       `json:"effective_at,omitempty"`
		Premises                                               []model.Premise  `json:"premises,omitempty"`
		PremisesRecorded                                       bool             `json:"premises_recorded,omitempty"`
	}{f.Kind, f.EntityRef, f.Summary, f.Doc, base, f.Proof, f.ExecutionContextRef, tags, evidence, refs, f.ObservedAt, f.AppliesTo, f.ClaimForm, f.EffectiveAt, premises, f.PremisesRecorded})
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func (s *Store) FactAtClaim(factID string, version uint64) (model.Fact, bool) {
	if s == nil || strings.TrimSpace(factID) == "" || version == 0 {
		return model.Fact{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[recordKey("fact", factID)]
	if !ok {
		return model.Fact{}, false
	}
	live, ok := r.value.(model.Fact)
	if !ok {
		return model.Fact{}, false
	}
	if live.ClaimVersion == version {
		return detachFact(live), true
	}
	if s.db.Memory == nil {
		return model.Fact{}, false
	}
	var out model.Fact
	found := false
	for _, c := range s.db.Memory.History {
		if c.Kind != "fact" || c.ID != factID || len(c.Value) == 0 {
			continue
		}
		var row model.Fact
		if json.Unmarshal(c.Value, &row) != nil {
			continue
		}
		if row.ClaimVersion == version {
			out, found = row, true
		}
	}
	if !found {
		return model.Fact{}, false
	}
	return detachFact(out), true
}

func (s *Store) FindDeclaration(intentID, sourceRef, declarationID string) (model.Fact, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sourceRef, declarationID = strings.TrimSpace(sourceRef), strings.TrimSpace(declarationID)
	if sourceRef == "" && declarationID == "" {
		return model.Fact{}, false
	}
	var adopt, adoptWithoutRef *model.Fact
	for i := range s.db.Facts {
		f := &s.db.Facts[i]
		if f.IntentID != intentID {
			continue
		}
		if sourceRef != "" && f.SourceRef == sourceRef {
			return detachFact(*f), true
		}
		if declarationID == "" || f.DeclarationID != declarationID {
			continue
		}
		if sourceRef != "" && f.SourceRef != "" {
			continue
		}
		if adopt == nil {
			adopt = f
		}
		if f.SourceRef == "" {
			adoptWithoutRef = f
		}
	}
	if adoptWithoutRef != nil {
		return detachFact(*adoptWithoutRef), true
	}
	if adopt != nil {
		return detachFact(*adopt), true
	}
	return model.Fact{}, false
}

type ClaimEntry struct {
	Version      uint64                       `json:"version"`
	Hash         string                       `json:"claim_hash,omitempty"`
	EnteredAt    time.Time                    `json:"entered_at,omitempty"`
	EnteredKnown bool                         `json:"entered_known"`
	Baseline     bool                         `json:"baseline,omitempty"`
	Invocation   *model.DeclarationInvocation `json:"invocation,omitempty"`
}

func (s *Store) FactClaimEntries(factID string) ([]ClaimEntry, bool) {
	if s == nil || strings.TrimSpace(factID) == "" {
		return nil, false
	}
	_, exists := s.FactByID(factID)
	entries := []ClaimEntry{}
	index := map[uint64]int{}
	upsert := func(version uint64) *ClaimEntry {
		if i, ok := index[version]; ok {
			return &entries[i]
		}
		entries = append(entries, ClaimEntry{Version: version})
		index[version] = len(entries) - 1
		return &entries[len(entries)-1]
	}
	for _, c := range s.History("fact", factID) {
		var row model.Fact
		decoded := len(c.Value) > 0 && json.Unmarshal(c.Value, &row) == nil
		if c.Operation == "baseline" {
			entry := upsert(versionOf(row, decoded))
			if entry.Baseline {
				continue
			}
			entry.Baseline = true
			if decoded && row.ClaimHash != "" {
				entry.Hash = row.ClaimHash
			}
			continue
		}
		if !decoded || row.ClaimVersion == 0 {
			continue
		}
		entry := upsert(row.ClaimVersion)
		if !entry.Baseline && !entry.EnteredKnown {
			entry.EnteredAt, entry.EnteredKnown = c.At, true
		}
		if row.ClaimHash != "" {
			entry.Hash = row.ClaimHash
		}
		if row.Invocation != nil {
			copied := *row.Invocation
			entry.Invocation = &copied
		}
	}
	return entries, exists
}

func versionOf(row model.Fact, decoded bool) uint64 {
	if !decoded {
		return 0
	}
	return row.ClaimVersion
}

func (s *Store) FindDerivedFact(intentID, kind, title string) (model.Fact, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.db.Facts {
		f := &s.db.Facts[i]
		if f.IntentID != intentID || f.Origin != model.OriginDerived || f.SourceRef != "" {
			continue
		}
		if f.Kind == kind && f.Title == title {
			return detachFact(*f), true
		}
	}
	return model.Fact{}, false
}
