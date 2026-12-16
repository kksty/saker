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

// ErrReviewConflict means a verdict was judged against an assertion that has
// since changed. Applying it to the new row would let an old proof speak for
// new content, so the write is refused and the fact stays unverified.
var ErrReviewConflict = errors.New("复核依据的断言版本已变化：旧结论不能落到新版本上")

// claimHash fingerprints the part of a fact a reviewer judges. The display
// title, withdrawal bookkeeping, origin and identity are excluded: renaming a
// row or recording a review must not invalidate the same proof. Evidence is
// included because adding evidence changes what the claim rests on — that is a
// new assertion, not the old one with a nicer label.
//
// The confidence slot holds the stored base (empty when undeclared), never a
// derived label: a base that moved because a premise was withdrawn is not an
// assertion change. ConfidenceSource/ProofSource are provenance for readers and
// are deliberately excluded, so adding or upgrading them cannot invalidate a
// review of the same assertion.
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
	base := f.DeclaredConfidence
	// The struct field order is the hash contract: reordering fields changes
	// every hash and would silently unverify the whole ledger. The scope is
	// appended last and omitted when nil, so rows written before scopes existed
	// keep their stored hash exactly; a scoped assertion is a different claim
	// and hashes differently even with identical wording.
	raw, _ := json.Marshal(struct {
		Kind, Entity, Summary, Doc, Confidence, Proof, Context string
		Tags, Evidence                                         []string
		Refs                                                   []model.Ref
		ObservedAt                                             any
		Scope                                                  *model.FactScope `json:"applies_to,omitempty"`
		ClaimForm                                              string           `json:"claim_form,omitempty"`
		// EffectiveAt is appended after the legacy fields with omitempty so a
		// row written before effective dates existed keeps its stored hash
		// byte-for-byte; a declared effective time becomes a new claim.
		EffectiveAt *time.Time `json:"effective_at,omitempty"`
	}{f.Kind, f.EntityRef, f.Summary, f.Doc, base, f.Proof, f.ExecutionContextRef, tags, evidence, refs, f.ObservedAt, f.AppliesTo, f.ClaimForm, f.EffectiveAt})
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// FindDeclaration resolves the explicit observation a declaration continues.
//
// Identity comes from the writer, never from the display text: a source ref is
// the strongest identity (an audit finding), otherwise the declaration id.
// Two different declarations with the same title are two observations, which is
// exactly what the old (intent, kind, title) rule could not express.
//
// A source ref is learned provenance, not a one-way upgrade: a line that later
// gains one adopts the row recorded for the same declaration id, and a line
// that omits one still continues that row. The previous rule only adopted in
// the first direction, so the same declaration id became a second fact when the
// later line dropped its source_ref (audit of 9006, 2026-11-19). Provenance is
// never erased by an omission: apply.declarationUpdate keeps the recorded
// source ref when the incoming line has none.
//
// A line naming a *different* source ref is not the same observation even when
// it reuses the declaration id: two explicit source identities must not
// collapse into one row, so that case still creates a separate fact.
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
			// Both sides name a source and they differ: not the same
			// observation, even under a reused declaration id.
			continue
		}
		if adopt == nil {
			adopt = f
		}
		if f.SourceRef == "" {
			adoptWithoutRef = f
		}
	}
	// Prefer the row with the weaker identity: the incoming line can describe
	// it without overwriting a stronger recorded provenance.
	if adoptWithoutRef != nil {
		return detachFact(*adoptWithoutRef), true
	}
	if adopt != nil {
		return detachFact(*adopt), true
	}
	return model.Fact{}, false
}

// ClaimEntry is one assertion version as recorded in the row journal. It
// separates the two times a reader needs: when the version entered the ledger
// (EnteredAt) and which tool call declared it. A baseline row was manufactured
// from an old ledger and has no recorded entry time, so EnteredKnown stays false
// instead of substituting the baseline write time.
type ClaimEntry struct {
	Version   uint64    `json:"version"`
	Hash      string    `json:"claim_hash,omitempty"`
	EnteredAt time.Time `json:"entered_at,omitempty"`
	// EnteredKnown is false when the version is only known from a history
	// baseline (old ledger with no journal) — its entry time is unknown.
	EnteredKnown bool `json:"entered_known"`
	// Baseline marks a version first seen only through a baseline row.
	Baseline bool `json:"baseline,omitempty"`
	// Invocation is the declaration call recorded on that row, when present.
	Invocation *model.DeclarationInvocation `json:"invocation,omitempty"`
}

// FactClaimEntries returns the assertion versions of one fact in journal order,
// each with the time it entered the ledger and the declaration call that wrote
// it. The bool reports whether the fact row exists.
//
// A version's entry time is the first non-baseline journal write whose row
// carries that version; a later display-only edit (title) keeps the same
// version and therefore keeps the original entry time. A version first seen in
// a baseline has no entry time: the baseline was written when the journal was
// created, not when the row entered the ledger.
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
		// A version first seen through a baseline may have entered the ledger
		// before the journal existed. A later write of the same version (a title
		// edit) does not prove when the assertion itself entered, so the entry
		// time stays unknown.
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

// versionOf reads a baseline row's claim version, if it decodes.
func versionOf(row model.Fact, decoded bool) uint64 {
	if !decoded {
		return 0
	}
	return row.ClaimVersion
}

// FindDerivedFact resolves the one derived row a completed run refreshes. It
// matches only derived notes: an explicit observation with the same title is a
// different fact, and merging it here would let a derived note overwrite (or be
// hidden by) a declaration the executor made on purpose. This is the whole
// remaining role of title matching, and it is deliberately unable to see
// declared rows.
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
