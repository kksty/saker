package material

import (
	"errors"
	"strings"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type State string

const (
	StateUsable              State = "usable"
	StateWithdrawn           State = "withdrawn"
	StateClueOnly            State = "clue_only"
	StateNoEvidence          State = "no_evidence"
	StateReferencesOnly      State = "references_only"
	StateEvidenceMissing     State = "evidence_missing"
	StateEvidencePending     State = "evidence_pending"
	StateEvidenceNoLedgerRow State = "no_ledger_row"
	StateEvidenceNoDigest    State = "no_digest"
	StateEvidenceAltered     State = "evidence_altered"
	StateEvidenceUnreadable  State = "evidence_unreadable"
	StateNotReviewEligible   State = "not_review_eligible"
	StateNotReportFinding    State = "not_report_finding"
	StateReferencesAlso      State = "references_also"
)

const (
	CodeRegistered        = "registered"
	CodeWithdrawn         = "withdrawn"
	CodeClueOnly          = "clue_only"
	CodeEvidenceMissing   = "evidence_missing"
	CodeEvidencePending   = "evidence_pending"
	CodeEvidenceIntegrity = "evidence_integrity"
	CodeNoEvidence        = "no_evidence"
	CodeReferencesOnly    = "references_only"
	CodeReviewEligible    = "review_eligible"
	CodeReviewNotEligible = "review_not_eligible"
	CodeFinding           = "finding"
	CodeScopeMaterial     = "scope_material"
	CodeClueMaterial      = "clue_material"
	CodeReferencesAlso    = "references_also"
	CodeFactMissing       = "fact_missing"
)

type Decision struct {
	Allowed bool   `json:"allowed"`
	State   State  `json:"state"`
	Code    string `json:"code"`
	Reason  string `json:"reason,omitempty"`
}

type EvidenceCheck struct {
	ID     string `json:"id,omitempty"`
	URI    string `json:"uri,omitempty"`
	Digest string `json:"digest,omitempty"`
	State  State  `json:"state"`
	Detail string `json:"detail,omitempty"`
}

type Assessment struct {
	FactID       string          `json:"fact_id"`
	Kind         string          `json:"kind"`
	Title        string          `json:"title"`
	ClaimVersion uint64          `json:"claim_version"`
	ClaimForm    string          `json:"claim_form,omitempty"`
	Assumption   bool            `json:"assumption,omitempty"`
	Registration Decision        `json:"registration"`
	Acceptance   Decision        `json:"acceptance"`
	Coverage     Decision        `json:"coverage"`
	Review       Decision        `json:"review"`
	Report       Decision        `json:"report"`
	Evidence     []EvidenceCheck `json:"evidence,omitempty"`
	Gaps         []string        `json:"gaps,omitempty"`
}

func (a Assessment) FindingEligible() bool {
	return a.Report.Allowed && a.Report.Code == CodeFinding
}

func (a Assessment) ScopeMaterialEligible() bool {
	return a.Report.Allowed && a.Report.Code == CodeScopeMaterial
}

func (a Assessment) BasisEligible() bool {
	return a.FindingEligible() || a.ScopeMaterialEligible()
}

type evidenceVerifier func(model.Evidence) error

type evidenceVerdict struct {
	err error
}

type Batch struct {
	caseRoot   string
	byEvidence map[string]model.Evidence
	verified   map[string]evidenceVerdict
}

func NewBatch(caseRoot string, db store.DB) *Batch {
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	return &Batch{caseRoot: caseRoot, byEvidence: byEvidence, verified: map[string]evidenceVerdict{}}
}

func (b *Batch) verify(e model.Evidence) error {
	if e.ID == "" {
		return evidence.Verify(b.caseRoot, e)
	}
	if verdict, ok := b.verified[e.ID]; ok {
		return verdict.err
	}
	err := evidence.Verify(b.caseRoot, e)
	b.verified[e.ID] = evidenceVerdict{err: err}
	return err
}

func (b *Batch) VerifyEvidence(e model.Evidence) error {
	return b.verify(e)
}

func (b *Batch) Assess(f model.Fact) Assessment {
	return AssessFact(f, b.byEvidence, b.verify)
}

func AssessFact(f model.Fact, byEvidence map[string]model.Evidence, verify evidenceVerifier) Assessment {
	out := Assessment{
		FactID: f.ID, Kind: f.Kind, Title: f.Title, ClaimVersion: f.ClaimVersion,
		ClaimForm: f.ClaimForm, Assumption: Assumed(f),
	}
	health, gaps := evidenceHealth(f, byEvidence, verify)
	out.Evidence, out.Gaps = health, gaps
	register := Decision{Allowed: true, State: StateUsable, Code: CodeRegistered, Reason: "已登记"}
	if f.Withdrawn() {
		register = Decision{State: StateWithdrawn, Code: CodeWithdrawn, Reason: "事实已撤回，历史记录只读保留"}
	}
	out.Registration = register

	blocked := blockedMaterial(f, health)
	clue := !model.ReviewableKind(f.Kind)
	integrity := blocked != nil && (blocked.State == StateEvidenceAltered || blocked.State == StateEvidenceUnreadable)

	switch {
	case f.Withdrawn():
		out.Acceptance = Decision{State: StateWithdrawn, Code: CodeWithdrawn, Reason: "事实已撤回，不能支持目标达成"}
	case integrity:
		out.Acceptance = *blocked
	case clue:
		out.Acceptance = Decision{State: StateClueOnly, Code: CodeClueOnly, Reason: clueReason(f.Kind) + "，不能支持目标达成"}
	case blocked != nil:
		out.Acceptance = *blocked
	default:
		out.Acceptance = Decision{Allowed: true, State: StateUsable, Code: CodeRegistered, Reason: "有可核对的原件与断言版本，可由验收理由说明用途"}
	}

	switch {
	case f.Withdrawn():
		out.Coverage = Decision{State: StateWithdrawn, Code: CodeWithdrawn, Reason: "事实已撤回，不纳入覆盖材料"}
	case integrity:
		out.Coverage = *blocked
	case clue:
		out.Coverage = Decision{State: StateClueOnly, Code: CodeClueOnly, Reason: clueReason(f.Kind) + "，只能解释范围，不能作为充分证据"}
	case blocked != nil && (blocked.State == StateEvidenceMissing || blocked.State == StateEvidenceNoLedgerRow || blocked.State == StateEvidenceNoDigest || blocked.State == StateEvidencePending):
		out.Coverage = *blocked
	case len(f.EvidenceIDs) == 0:
		out.Coverage = noEvidenceDecision(f)
	case len(f.Refs) > 0:
		out.Coverage = Decision{State: StateReferencesAlso, Code: CodeReferencesAlso, Reason: "另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）"}
	default:
		out.Coverage = Decision{Allowed: true, State: StateUsable, Code: CodeRegistered, Reason: "原件已登记且带可校验摘要（本次未重算字节）"}
	}

	if f.Withdrawn() {
		out.Review = Decision{State: StateWithdrawn, Code: CodeWithdrawn, Reason: "事实已撤回，不再判定"}
	} else if !model.IndependentReviewKind(f.Kind) {
		out.Review = Decision{State: StateNotReviewEligible, Code: CodeReviewNotEligible, Reason: reviewReason(f.Kind)}
	} else {
		out.Review = Decision{Allowed: true, State: StateUsable, Code: CodeReviewEligible, Reason: "漏洞或凭据结论进入独立复核队列；批准与否不决定目标是否达成"}
	}

	out.Report = reportDecision(f, blocked, clue)
	return out
}

func Assumed(f model.Fact) bool {
	return f.ClaimForm == model.ClaimFormHypothesis || f.Assumption()
}

func AssessLedger(db store.DB, f model.Fact) Assessment {
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	return AssessFact(f, byEvidence, nil)
}

func AssessDB(caseRoot string, db store.DB, f model.Fact) Assessment {
	return NewBatch(caseRoot, db).Assess(f)
}

func AssessAllDB(caseRoot string, db store.DB) []Assessment {
	batch := NewBatch(caseRoot, db)
	out := make([]Assessment, 0, len(db.Facts))
	for _, f := range db.Facts {
		out = append(out, batch.Assess(f))
	}
	return out
}

func reportDecision(f model.Fact, blocked *Decision, clue bool) Decision {
	switch {
	case f.Withdrawn():
		return Decision{State: StateWithdrawn, Code: CodeWithdrawn, Reason: "事实已撤回，不进入报告材料"}
	case clue:
		if blocked != nil && (blocked.State == StateEvidenceAltered || blocked.State == StateEvidenceUnreadable) {
			return *blocked
		}
		return Decision{State: StateClueOnly, Code: CodeClueMaterial, Reason: "线索不进入发现正文，可在权限内解释范围与局限"}
	case blocked != nil:
		return *blocked
	default:
		if model.ReportFindingKind(f.Kind) {
			return Decision{Allowed: true, State: StateUsable, Code: CodeFinding, Reason: "可进入发现清单；是否作为当前版本交付另按报告完整性与差异判断"}
		}
		return Decision{Allowed: true, State: StateUsable, Code: CodeScopeMaterial, Reason: "作为评估范围、条件与局限的材料进入快照，不进入发现正文"}
	}
}

func evidenceHealth(f model.Fact, byEvidence map[string]model.Evidence, verify evidenceVerifier) ([]EvidenceCheck, []string) {
	var checks []EvidenceCheck
	var gaps []string
	seen := map[string]bool{}
	for _, id := range f.EvidenceIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		e, ok := byEvidence[id]
		if !ok {
			checks = append(checks, EvidenceCheck{ID: id, State: StateEvidenceNoLedgerRow, Detail: "图谱里没有这一行"})
			gaps = append(gaps, "证据 "+id+" 在账本里没有记录")
			continue
		}
		check := EvidenceCheck{ID: e.ID, URI: e.URI, Digest: e.Digest, State: StateUsable}
		switch {
		case !store.EvidenceVerifiable(e):
			check.State, check.Detail = StateEvidenceNoDigest, "没有登记摘要"
			gaps = append(gaps, e.URI+" 没有登记摘要")
		case verify != nil:
			err := verify(e)
			switch {
			case err == nil:
			case errors.Is(err, evidence.ErrDigestMismatch):
				check.State, check.Detail = StateEvidenceAltered, "登记摘要与当前字节不一致："+err.Error()
				gaps = append(gaps, e.URI+" 原件校验失败："+err.Error())
			case errors.Is(err, evidence.ErrNoDigest):
				check.State, check.Detail = StateEvidenceNoDigest, err.Error()
				gaps = append(gaps, e.URI+" 没有登记摘要")
			case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
				check.State, check.Detail = StateEvidenceMissing, err.Error()
				gaps = append(gaps, e.URI+" 原件不在")
			default:
				check.State, check.Detail = StateEvidenceUnreadable, err.Error()
				gaps = append(gaps, e.URI+" 原件无法读取："+err.Error())
			}
		}
		checks = append(checks, check)
	}
	if len(f.EvidenceIDs) == 0 && len(f.PendingEvidence) == 0 {
		if len(f.Refs) > 0 {
			gaps = append(gaps, "只有引用，没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）")
		} else {
			gaps = append(gaps, "没有可核对的原件")
		}
	}
	if len(f.PendingEvidence) > 0 {
		gaps = append(gaps, "声明原件未完整保全（具体未登记项未记录）")
	}
	if len(f.Refs) > 0 && (len(f.EvidenceIDs) > 0 || len(f.PendingEvidence) > 0) {
		gaps = append(gaps, "另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）")
	}
	return checks, gaps
}

func blockedMaterial(f model.Fact, checks []EvidenceCheck) *Decision {
	if len(f.EvidenceIDs) == 0 {
		if len(f.PendingEvidence) > 0 {
			d := Decision{State: StateEvidencePending, Code: CodeEvidencePending, Reason: "声明了原件但未确认登记（可能尚未收口或保全未成功）：具体未登记项未记录"}
			return &d
		}
		d := noEvidenceDecision(f)
		return &d
	}
	first := func(state State) *EvidenceCheck {
		for i := range checks {
			if checks[i].State == state {
				return &checks[i]
			}
		}
		return nil
	}
	if c := first(StateEvidenceAltered); c != nil {
		d := Decision{State: StateEvidenceAltered, Code: CodeEvidenceIntegrity, Reason: "原件校验失败：" + c.Detail}
		return &d
	}
	if c := first(StateEvidenceUnreadable); c != nil {
		d := Decision{State: StateEvidenceUnreadable, Code: CodeEvidenceIntegrity, Reason: "原件读取失败：" + c.Detail}
		return &d
	}
	if c := first(StateEvidenceNoLedgerRow); c != nil {
		d := Decision{State: StateEvidenceNoLedgerRow, Code: CodeEvidenceMissing, Reason: "引用的证据行不在账本里：" + c.ID}
		return &d
	}
	if c := first(StateEvidenceNoDigest); c != nil {
		d := Decision{State: StateEvidenceNoDigest, Code: CodeEvidenceMissing, Reason: "原件没有保全摘要，不能复核：" + c.URI}
		return &d
	}
	if c := first(StateEvidenceMissing); c != nil {
		d := Decision{State: StateEvidenceMissing, Code: CodeEvidenceMissing, Reason: "原件不在：" + c.URI}
		return &d
	}
	if len(f.PendingEvidence) > 0 {
		d := Decision{State: StateEvidencePending, Code: CodeEvidencePending, Reason: "声明原件未完整保全（具体未登记项未记录）"}
		return &d
	}
	return nil
}

func noEvidenceDecision(f model.Fact) Decision {
	if len(f.Refs) > 0 {
		return Decision{State: StateReferencesOnly, Code: CodeReferencesOnly, Reason: "只有引用，没有可核对的原件"}
	}
	return Decision{State: StateNoEvidence, Code: CodeNoEvidence, Reason: "没有可核对的原件"}
}

func clueReason(kind string) string {
	return "线索（" + strings.TrimSpace(kind) + "），不是结论"
}

func reviewReason(kind string) string {
	switch kind {
	case "source", "artifact":
		return "源码/工件观察可用于特定验收，但不会因此自动进入独立复核队列"
	default:
		return "复核队列只接收未撤回的漏洞或凭据结论；" + clueReason(kind) + "不进入队列"
	}
}
