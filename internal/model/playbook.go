package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// FactIndex is the one place a fact-id index is built for playbook provenance.
// Callers must not keep their own map: two indexes over different snapshots
// would let the "[确认]" label and the recall gate answer differently for the
// same row.
func FactIndex(facts []Fact) map[string]Fact {
	index := make(map[string]Fact, len(facts))
	for _, f := range facts {
		index[f.ID] = f
	}
	return index
}

// CanonicalPlaybookText is the formatting layer of the content version. It
// unifies line endings, collapses each line's whitespace runs and drops blank
// lines, so reflowing a paragraph or changing CRLF/LF does not count as a new
// assertion. It deliberately does not fold Unicode composition (the module has
// no normalisation dependency): two byte-different spellings of the same text
// hash differently, which can only make an edit look substantive — it can never
// let a changed assertion pass as the old one.
func CanonicalPlaybookText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		lines = append(lines, strings.Join(fields, " "))
	}
	return strings.Join(lines, "\n")
}

// PlaybookContentDigest is the canonical identity of the asserted content:
// applicability (When), body (Doc) and result (Outcome), each normalised by
// CanonicalPlaybookText. Tags are not part of the assertion (they classify, not
// claim), which is why re-tagging never invalidates a confirmation.
func PlaybookContentDigest(when, doc, outcome string) string {
	h := sha256.New()
	for _, part := range []string{CanonicalPlaybookText(when), CanonicalPlaybookText(doc), strings.TrimSpace(outcome)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ContentDigest is the digest of the row's current content.
func (p Playbook) ContentDigest() string {
	return PlaybookContentDigest(p.When, p.Doc, p.Outcome)
}

// SourceProblem is the single provenance predicate: it returns the first reason
// a playbook's sources cannot support the "confirmed" label, or "" when every
// source qualifies. Checks run in order: source missing, bound claim version
// match, fact kind (notes cannot confirm), original evidence present, and not
// withdrawn or rejected.
func (p Playbook) SourceProblem(facts map[string]Fact) string {
	for _, id := range p.FromFactIDs {
		f, ok := facts[id]
		if !ok {
			return fmt.Sprintf("来源事实 %s 不存在", id)
		}
		stamped, bound := p.FromFactClaims[id]
		if !bound {
			return fmt.Sprintf("来源事实 %s 的确认版本未知，需按当前断言重新确认", id)
		}
		if f.ClaimVersion != stamped {
			return fmt.Sprintf("来源事实 %s 已更新（确认时 v%d，当前 v%d），需按新版本重新确认", id, stamped, f.ClaimVersion)
		}
		if !ReviewableKind(f.Kind) {
			return fmt.Sprintf("来源事实 %s 是线索（%s），不能确认打法", id, f.Kind)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Sprintf("来源事实 %s 没有原始证据", id)
		}
		if f.Unusable() {
			return fmt.Sprintf("来源事实 %s 已撤回或已否定", id)
		}
	}
	return ""
}

// ContentProblem is the content half of the same predicate: it returns "" when
// the newest confirmation receipt was written for the row's current content, or
// the reason the receipt belongs to older content.
//
// Legacy compatibility: receipts written before content versioning carry no
// ContentHash. The row's ContentVersion is 0 until the new write path performs a
// substantive rewrite, so a legacy receipt is accepted as bound to the current
// content (the source rule still decides); once the content has been rewritten
// under versioning while the newest receipt is still unbound, the receipt can no
// longer cover it and the row is reported as unconfirmed.
func (p Playbook) ContentProblem() string {
	if len(p.Confirmations) == 0 {
		// A row declared before receipts existed has nothing to compare; its
		// sources remain the only available evidence.
		return ""
	}
	last := p.Confirmations[len(p.Confirmations)-1]
	if last.ContentHash == "" {
		if p.ContentVersion == 0 {
			return ""
		}
		return fmt.Sprintf("最后一次确认回执没有绑定内容版本（历史回执），当前内容已改写为 v%d，原确认不覆盖当前内容，需按新内容重新确认", p.ContentVersion)
	}
	if last.ContentVersion != p.ContentVersion || last.ContentHash != p.ContentDigest() {
		return fmt.Sprintf("当前内容已不是最后一次确认的内容（确认 v%d，当前 v%d），原确认属于旧内容/旧条件/旧结果，需按新内容重新确认", last.ContentVersion, p.ContentVersion)
	}
	return ""
}

// WithSourceState annotates a copy with the read-side judgement. The stored
// Status is the writer's declaration and is never rewritten; SourceChanged and
// ContentChanged say that a stored confirmation no longer rests on the current
// claims or on the current content. Both are computed here so every reader (the
// console list, the brief, recall, the detail page) reaches the same answer.
func (p Playbook) WithSourceState(facts map[string]Fact) Playbook {
	p.SourceChange = p.SourceProblem(facts)
	p.SourceChanged = p.SourceChange != "" && p.Status == PlaybookConfirmed
	p.ContentChange = p.ContentProblem()
	p.ContentChanged = p.ContentChange != ""
	return p
}

// Confirmed is the only reading of the confirmation label. Status records what
// the writer declared; it is never the answer by itself. A confirmed label needs
// a non-empty provenance, every source to pass SourceProblem, and the newest
// confirmation receipt to be bound to the current content version and digest.
// Everything is re-derived on every read: a source withdrawn or corrected
// afterwards downgrades the row without rewriting it, and re-citing the source
// at its current claim version (with the same content) restores it.
func (p Playbook) Confirmed(facts map[string]Fact) bool {
	return p.Status == PlaybookConfirmed && len(p.FromFactIDs) > 0 && p.SourceProblem(facts) == "" && p.ContentProblem() == ""
}
