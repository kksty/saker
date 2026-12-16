package api

import (
	"fmt"
	"net/http"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// premiseReadiness is one mounted fact as it stands now: its ledger state,
// assertion version, observation time, latest passing review record, and the
// integrity of its registered originals. It is a view, not a verdict.
type premiseReadiness struct {
	ID           string `json:"id"`
	Title        string `json:"title,omitempty"`
	ClaimVersion uint64 `json:"claim_version,omitempty"`
	// Status is the three-state ledger view: recorded (present, not withdrawn),
	// withdrawn, or missing. There is no verification state.
	Status string `json:"status"`
	// ObservedAt is when the writer says the assertion was observed, rendered
	// in the stored zone ("2006-01-02 15:04"). The version freeze only notices
	// ledger edits, never the environment an old assertion recorded, so the
	// reader gets the age as a fact and judges freshness against the current
	// time. Empty when the fact states no observation time.
	ObservedAt string `json:"observed_at,omitempty"`
	// EffectiveAt is the document-declared effective time, rendered in the
	// stored zone. Empty means the document did not provide one; it is not
	// filled from observed_at or the ledger clocks.
	EffectiveAt string `json:"effective_at,omitempty"`
	// Integrity is the byte check of the fact's registered originals.
	Integrity string `json:"integrity"`
	// Evidence is the number of registered evidence rows (len(EvidenceIDs)).
	// DeclaredEvidence is the size of the retained resolvable-file declaration
	// path set the row keeps while preservation is incomplete; it is NOT the
	// number of pending/unregistered items and the declared paths may include
	// already registered entries. It is also NOT the complete citation set the
	// writer declared: missing files, URLs and artifacts live in Refs, are never
	// counted as evidence and are not part of this set. EvidenceIncomplete
	// marks that retained set, and EvidenceNote spells out the uncertainty
	// (which paths are unregistered is not recorded by the ledger). These are
	// read-side fields, not a verdict; readiness never carries the declared
	// paths themselves.
	Evidence           int    `json:"evidence"`
	DeclaredEvidence   int    `json:"declared_evidence,omitempty"`
	EvidenceIncomplete bool   `json:"evidence_incomplete,omitempty"`
	EvidenceNote       string `json:"evidence_note,omitempty"`
	// Refs are the fact's citations that have no registered original (a file
	// that is gone, a URL, an artifact id), in the same {scheme,locator} shape
	// as the agent fact view. They are citations, not evidence, and are not the
	// declared path set. Only a recorded premise row exposes them: a withdrawn
	// row is not a current premise and a missing mount has no fact to read, so
	// neither newly exposes citations (operator and session alike).
	Refs []model.Ref `json:"refs,omitempty"`
	// Reason explains a missing row or a non-intact original.
	Reason string `json:"reason,omitempty"`
	// Notice is the reminder that the producing direction has not settled.
	Notice string `json:"notice,omitempty"`
	// EntityRef and Scope are the fact's recorded entity and its standing
	// against this direction's target entity set (own|other|unknown). They are
	// display labels, not a verdict on the fact.
	EntityRef string `json:"entity_ref,omitempty"`
	Scope     string `json:"scope,omitempty"`
	// OutOfScope is true when a mounted premise records another target's
	// entity. It is a hint that the premise may be an analogy; dispatch is not
	// blocked and the fact keeps its recorded state.
	OutOfScope  bool   `json:"premise_out_of_scope,omitempty"`
	ReviewID    string `json:"review_id,omitempty"`
	VerifierRun string `json:"verifier_run,omitempty"`
}

type intentReadiness struct {
	IntentID string `json:"intent_id"`
	// TargetEntityRefs is the set the scope labels were derived from: the
	// recorded interest entities, or the entities of the direction's mounted
	// facts (and, when none records one, its reference facts).
	TargetEntityRefs []string           `json:"target_entity_refs,omitempty"`
	Premises         []premiseReadiness `json:"premises"`
}

type readinessInputs struct {
	facts   map[string]model.Fact
	proofs  map[string]model.Evidence
	reviews []model.Review
}

func newReadinessInputs(db store.DB) readinessInputs {
	inputs := readinessInputs{
		facts:   make(map[string]model.Fact, len(db.Facts)),
		proofs:  make(map[string]model.Evidence, len(db.Evidence)),
		reviews: db.Reviews,
	}
	for _, f := range db.Facts {
		inputs.facts[f.ID] = f
	}
	for _, e := range db.Evidence {
		inputs.proofs[e.ID] = e
	}
	return inputs
}

// Readiness lists each mounted fact as it stands now. It judges nothing: a
// withdrawn or missing row is reported as the ledger holds it, and the
// goal-completion evidence rules live with the goal handlers.
//
// checkBytes re-hashes every registered original. The board cannot afford to
// look up every file, while the session's premise projection must answer with
// the same predicate the freeze records.
func (s *Server) readiness(db store.DB, in model.Intent, checkBytes bool) intentReadiness {
	return s.readinessFromInputs(newReadinessInputs(db), in, checkBytes)
}

func (s *Server) readinessFromInputs(inputs readinessInputs, in model.Intent, checkBytes bool) intentReadiness {
	out := intentReadiness{
		IntentID:         in.ID,
		TargetEntityRefs: board.TargetEntityRefList(in, inputs.facts),
		Premises:         []premiseReadiness{},
	}
	target := board.TargetEntityRefs(in, inputs.facts)
	for _, id := range in.FromFactIDs {
		f, ok := inputs.facts[id]
		if !ok {
			out.Premises = append(out.Premises, premiseReadiness{ID: id, Status: premiseMissing, Integrity: "unknown", Reason: "挂载记录不存在"})
			continue
		}
		status := premiseRecorded
		if f.Withdrawn() {
			status = premiseWithdrawn
		}
		scope := board.FactEntityScope(f, target)
		readout := f.EvidenceReadout()
		row := premiseReadiness{
			ID: id, Title: f.Title, Status: status, ClaimVersion: f.ClaimVersion,
			Evidence: readout.Evidence, DeclaredEvidence: readout.DeclaredEvidence,
			EvidenceIncomplete: readout.EvidenceIncomplete, EvidenceNote: readout.EvidenceNote,
			Integrity: "none",
			EntityRef: f.EntityRef, Scope: scope, OutOfScope: scope == board.EntityScopeOther,
		}
		if status == premiseRecorded && len(f.Refs) > 0 {
			row.Refs = append([]model.Ref(nil), f.Refs...)
		}
		if f.ObservedAt != nil {
			row.ObservedAt = f.ObservedAt.Format(observedAtLayout)
		}
		if f.EffectiveAt != nil {
			row.EffectiveAt = f.EffectiveAt.Format(observedAtLayout)
		}
		if s.Store != nil {
			if owner := s.Store.PremiseOwnerStillLive(f, in.ID); owner != "" {
				row.Notice = store.UnsettledPremiseSourceReason(owner, f.ClaimVersion)
			}
		}
		if proof, proven := model.CurrentProof(f, inputs.reviews); proven {
			row.ReviewID, row.VerifierRun = proof.ID, proof.VerifierRun
		}
		if len(f.EvidenceIDs) > 0 {
			row.Integrity = "not_checked"
			if checkBytes {
				row.Integrity = "intact"
			}
			for _, eid := range f.EvidenceIDs {
				e, exists := inputs.proofs[eid]
				if !exists || !store.EvidenceVerifiable(e) {
					row.Reason = fmt.Sprintf("原件 %s 不在账本里或没有保全摘要", eid)
					row.Integrity = "missing"
					break
				}
				if !checkBytes {
					continue
				}
				if err := evidence.Verify(s.CaseRoot, e); err != nil {
					row.Reason = fmt.Sprintf("证据 %s：%v", eid, err)
					row.Integrity = "invalid"
					break
				}
			}
		}
		out.Premises = append(out.Premises, row)
	}
	return out
}

func (s *Server) getIntentReadiness(w http.ResponseWriter, r *http.Request) {
	db := s.Store.Snapshot()
	for _, in := range db.Intents {
		if in.ID == r.PathValue("id") {
			out := s.readiness(db, in, r.URL.Query().Get("verify_bytes") == "1")
			if harnessSession(r) {
				for i := range out.Premises {
					switch out.Premises[i].Status {
					case premiseWithdrawn, premiseMissing:
						out.Premises[i].Title = ""
					}
				}
			}
			writeJSON(w, 200, out)
			return
		}
	}
	writeErr(w, 404, "意图不存在")
}
