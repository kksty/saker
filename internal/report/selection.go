package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/material"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type MaterialCounts struct {
	Findings          int `json:"findings"`
	Basis             int `json:"basis"`
	Clues             int `json:"clues"`
	Withdrawn         int `json:"withdrawn"`
	FindingCandidates int `json:"finding_candidates"`
	BasisEligible     int `json:"basis_eligible"`
	Total             int `json:"total"`
}

type MaterialGap struct {
	Fact   string   `json:"fact"`
	Title  string   `json:"title,omitempty"`
	Kind   string   `json:"kind,omitempty"`
	Role   string   `json:"role,omitempty"`
	State  string   `json:"state,omitempty"`
	Code   string   `json:"code,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Gaps   []string `json:"gaps,omitempty"`
}

type FactAssessment struct {
	Fact       model.Fact
	Assessment material.Assessment
}

type Selection struct {
	All       []FactAssessment
	Findings  []model.Fact
	Basis     []model.Fact
	Clues     []FactAssessment
	Withdrawn []FactAssessment
	Missing   []EvidenceIssue
	Conflicts []EvidenceIssue
	Counts    MaterialCounts
}

func Collect(caseRoot string, db store.DB) Selection {
	return collect(caseRoot, db, true)
}

func selectLedger(db store.DB) Selection {
	return collect("", db, false)
}

func collect(caseRoot string, db store.DB, verify bool) Selection {
	sel := Selection{}
	facts := append([]model.Fact(nil), db.Facts...)
	sort.SliceStable(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	byEvidence := map[string]model.Evidence(nil)
	if !verify {
		byEvidence = make(map[string]model.Evidence, len(db.Evidence))
		for _, e := range db.Evidence {
			byEvidence[e.ID] = e
		}
	}
	var required []model.Fact
	var batch *material.Batch
	if verify {
		batch = material.NewBatch(caseRoot, db)
	}
	for _, f := range facts {
		var a material.Assessment
		if verify {
			a = batch.Assess(f)
		} else {
			a = material.AssessFact(f, byEvidence, nil)
		}
		sel.All = append(sel.All, FactAssessment{Fact: f, Assessment: a})
		if f.Withdrawn() {
			sel.Withdrawn = append(sel.Withdrawn, FactAssessment{Fact: f, Assessment: a})
			sel.Counts.Withdrawn++
			continue
		}
		if model.ReviewableKind(f.Kind) {
			required = append(required, f)
		}
		switch {
		case a.FindingEligible():
			sel.Findings = append(sel.Findings, f)
			sel.Counts.Findings++
		case a.ScopeMaterialEligible():
			sel.Basis = append(sel.Basis, f)
			sel.Counts.Basis++
		default:
			sel.Clues = append(sel.Clues, FactAssessment{Fact: f, Assessment: a})
			sel.Counts.Clues++
		}
		if model.ReportFindingKind(f.Kind) {
			sel.Counts.FindingCandidates++
		}
	}
	sel.Counts.BasisEligible = sel.Counts.Findings + sel.Counts.Basis
	sel.Counts.Total = len(facts)
	if verify {
		sel.Missing, sel.Conflicts = evidenceIssuesForVerify(caseRoot, db, required, batch.VerifyEvidence)
	}
	return sel
}

func (s Selection) Err() error {
	if len(s.Conflicts) > 0 {
		return digestConflictError(issueTexts(s.Conflicts))
	}
	if len(s.Missing) > 0 {
		return evidenceInputIssuesError(s.Missing)
	}
	if s.Counts.BasisEligible == 0 {
		return materialBasisError(s)
	}
	return nil
}

func (s Selection) CanGenerate() bool { return s.Err() == nil }

func (s Selection) BlockCode() string {
	if len(s.Conflicts) > 0 {
		return "evidence_integrity"
	}
	for _, issue := range s.Missing {
		switch issue.Kind {
		case EvidenceNoDigest:
			return "evidence_no_digest"
		case EvidenceUnreadable:
			return "evidence_unreadable"
		}
	}
	if len(s.Missing) > 0 {
		return "evidence_missing"
	}
	if s.Counts.BasisEligible == 0 {
		return "no_materials"
	}
	return ""
}

func (s Selection) Gaps() []MaterialGap {
	out := make([]MaterialGap, 0, len(s.Clues))
	for _, c := range s.Clues {
		gap := MaterialGap{
			Fact: c.Fact.ID, Title: c.Fact.Title, Kind: c.Fact.Kind, Role: "clue",
			State: string(c.Assessment.Report.State), Code: c.Assessment.Report.Code,
			Reason: c.Assessment.Report.Reason, Gaps: c.Assessment.Gaps,
		}
		out = append(out, gap)
	}
	return out
}

func (s Selection) WithdrawnFindings() int {
	n := 0
	for _, w := range s.Withdrawn {
		if model.ReportFindingKind(w.Fact.Kind) {
			n++
		}
	}
	return n
}

func (s Selection) HasBasis() bool {
	return len(s.Findings) > 0 || len(s.Basis) > 0
}

func materialBasisError(s Selection) error {
	if len(s.All) == 0 {
		return fmt.Errorf("还不能生成报告：账本里没有已登记的事实，无法说明评估已开展；计划和意图本身不构成评估依据，至少需要一条带可核对原件的评估记录（source/artifact 等，或带可核对原件的 vuln/cred 发现）后才能生成报告，本次不生成零发现结论")
	}
	live := 0
	for _, a := range s.All {
		if !a.Fact.Withdrawn() {
			live++
		}
	}
	if live == 0 {
		return fmt.Errorf("还不能生成报告：账本里的记录都已撤回，没有可用的评估依据，无法说明当前评估结果，不能出具零发现报告")
	}
	reasons := make([]string, 0, len(s.Clues))
	for _, c := range s.Clues {
		reason := strings.TrimSpace(c.Assessment.Report.Reason)
		if reason == "" {
			reason = "不能作为评估依据"
		}
		reasons = append(reasons, fmt.Sprintf("%s（%s：%s）", c.Fact.ID, c.Fact.Kind, reason))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "没有符合条件的事实")
	}
	return fmt.Errorf("还不能生成报告：至少需要一条可核对原件的评估依据（source/artifact/host/service/access 等，或带可核对原件的 vuln/cred 发现）；线索、未核实内容与计划只能说明范围与局限，不能单独构成评估依据，也无法说明评估已开展；本次不生成零发现结论。当前未满足条件的材料：%s", strings.Join(reasons, "；"))
}
