package model

import "fmt"

// EvidenceReadout is the read-side summary of a fact's evidence:
//
//   - Evidence is the number of registered evidence rows (len(EvidenceIDs)).
//   - DeclaredEvidence/DeclaredEvidencePaths are present only when the fact row
//     retains a declaration's resolvable-file path set while the ledger has not
//     confirmed that all of it was registered (PendingEvidence). "Resolvable-
//     file" is the boundary: the set holds declared file paths that existed
//     when the declaration was resolved and that the row keeps while
//     preservation is unconfirmed. It is NOT the complete set of citations the
//     writer declared — files that were already missing, URLs and artifact ids
//     never enter it; they are recorded separately in Fact.Refs and are never
//     counted as evidence. The count is the size of that retained set, not the
//     number of unregistered items; the paths may already have registered
//     entries. The legacy stored JSON field name is still pending_evidence, but
//     read projections expose it as declared paths and never as a pending
//     count.
//   - EvidenceIncomplete says the read-side preservation state of that retained
//     set is not confirmed complete; it does not say every declared path is
//     missing or how many are, and it says nothing about Fact.Refs (which have
//     no original to preserve and are reported on their own).
//   - EvidenceNote states the uncertainty in plain language: for registered=0
//     the declaration may simply not have settled yet or preservation may have
//     failed; when the unregistered items cannot be identified, the ledger does
//     not record them.
//
// This is derived display state, never stored and never part of claimHash.
type EvidenceReadout struct {
	Evidence                       int      `json:"evidence"`
	DeclaredEvidence               int      `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths          []string `json:"declared_evidence_paths,omitempty"`
	DeclaredEvidencePathsTruncated bool     `json:"declared_evidence_paths_truncated,omitempty"`
	EvidenceIncomplete             bool     `json:"evidence_incomplete,omitempty"`
	EvidenceNote                   string   `json:"evidence_note,omitempty"`
}

// EvidenceReadout derives the reader-facing evidence summary from the stored
// fact. It only reads/copies fields and never mutates the fact.
func (f Fact) EvidenceReadout() EvidenceReadout {
	out := EvidenceReadout{Evidence: len(f.EvidenceIDs)}
	declared := len(f.PendingEvidence)
	if declared == 0 {
		return out
	}
	out.DeclaredEvidence = declared
	out.DeclaredEvidencePaths = append([]string(nil), f.PendingEvidence...)
	out.EvidenceIncomplete = true
	out.EvidenceNote = evidenceReadoutNote(len(f.EvidenceIDs), declared)
	return out
}

func evidenceReadoutNote(registered, declared int) string {
	switch {
	case registered == 0:
		return fmt.Sprintf(
			"已登记 0 份；声明原件 %d 份，可能尚未收口或保全未成功；具体未登记项账本未记录，无法确定。",
			declared)
	case registered < declared:
		return fmt.Sprintf(
			"已登记 %d 份；声明原件 %d 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。",
			registered, declared)
	default:
		return fmt.Sprintf(
			"已登记 %d 份；账本保留了声明原件 %d 份的声明路径集合，未确认全部声明路径已登记；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。",
			registered, declared)
	}
}
