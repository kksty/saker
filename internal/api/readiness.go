package api

import (
	"fmt"
	"net/http"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type premiseReadiness struct {
	ID                 string      `json:"id"`
	Title              string      `json:"title,omitempty"`
	ClaimVersion       uint64      `json:"claim_version,omitempty"`
	Status             string      `json:"status"`
	ObservedAt         string      `json:"observed_at,omitempty"`
	EffectiveAt        string      `json:"effective_at,omitempty"`
	Integrity          string      `json:"integrity"`
	Evidence           int         `json:"evidence"`
	DeclaredEvidence   int         `json:"declared_evidence,omitempty"`
	EvidenceIncomplete bool        `json:"evidence_incomplete,omitempty"`
	EvidenceNote       string      `json:"evidence_note,omitempty"`
	Refs               []model.Ref `json:"refs,omitempty"`
	Reason             string      `json:"reason,omitempty"`
	Notice             string      `json:"notice,omitempty"`
	EntityRef          string      `json:"entity_ref,omitempty"`
	Scope              string      `json:"scope,omitempty"`
	OutOfScope         bool        `json:"premise_out_of_scope,omitempty"`
	ReviewID           string      `json:"review_id,omitempty"`
	VerifierRun        string      `json:"verifier_run,omitempty"`
}

type intentReadiness struct {
	IntentID         string             `json:"intent_id"`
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
