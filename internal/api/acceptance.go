package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/material"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type materialProblem struct {
	Code       string
	FactID     string
	Message    string
	Assessment material.Assessment
}

type acceptanceReview struct {
	From         []string
	Assessments  []material.Assessment
	ByFact       map[string]material.Assessment
	MissingFacts []string
	Problem      *materialProblem
}

type acceptanceExpected struct {
	GoalID            string            `json:"goal_id,omitempty"`
	GoalRevision      uint64            `json:"goal_revision"`
	DocumentRevision  uint64            `json:"document_revision"`
	From              []string          `json:"from"`
	FromClaimVersions map[string]uint64 `json:"from_claim_versions"`
	EvidenceDigests   map[string]string `json:"evidence_digests"`
}

type acceptanceChange struct {
	Kind        string `json:"kind"`
	ID          string `json:"id,omitempty"`
	From        string `json:"from,omitempty"`
	To          string `json:"to,omitempty"`
	Description string `json:"description"`
}

type acceptanceDraft struct {
	GoalID            string                 `json:"goal_id"`
	GoalRevision      uint64                 `json:"goal_revision"`
	DocumentRevision  uint64                 `json:"document_revision"`
	From              []string               `json:"from"`
	FromClaimVersions map[string]uint64      `json:"from_claim_versions"`
	EvidenceDigests   map[string]string      `json:"evidence_digests"`
	CoverageReceipt   *model.CoverageReceipt `json:"coverage_receipt"`
	Materials         []material.Assessment  `json:"materials"`
	Expected          acceptanceExpected     `json:"expected"`
}

func (s *Server) goalAcceptance(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "goal_invalid", "error": "目标 id 不能为空"})
		return
	}
	known := false
	for _, g := range s.Store.Goals() {
		if g.ID == id {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "goal not found")
		return
	}
	from := cleanReceiptFactIDs(r.URL.Query()["from"])
	review := s.assessAcceptanceFacts(from)
	expected := s.currentAcceptanceSnapshot(id, from)
	draft := acceptanceDraft{
		GoalID:            expected.GoalID,
		GoalRevision:      expected.GoalRevision,
		DocumentRevision:  expected.DocumentRevision,
		From:              expected.From,
		FromClaimVersions: expected.FromClaimVersions,
		EvidenceDigests:   expected.EvidenceDigests,
		CoverageReceipt:   s.coverageReceipt(id, from),
		Materials:         review.Assessments,
		Expected:          expected,
	}
	if draft.Materials == nil {
		draft.Materials = []material.Assessment{}
	}
	writeJSON(w, http.StatusOK, draft)
}

func (s *Server) factUses(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "fact id 不能为空")
		return
	}
	db := s.Store.Snapshot()
	var f model.Fact
	found := false
	for _, candidate := range db.Facts {
		if candidate.ID == id {
			f, found = candidate, true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "fact not found")
		return
	}
	if harnessSession(r) {
		facts := []model.Fact{f}
		s.Store.ProjectSessionFacts(facts)
		f = facts[0]
	}
	writeJSON(w, http.StatusOK, material.AssessDB(s.CaseRoot, db, f))
}

func (s *Server) assessAcceptanceFacts(from []string) acceptanceReview {
	ids := cleanReceiptFactIDs(from)
	review := acceptanceReview{
		From:        ids,
		Assessments: make([]material.Assessment, 0, len(ids)),
		ByFact:      make(map[string]material.Assessment, len(ids)),
	}
	db := s.Store.Snapshot()
	byID := make(map[string]model.Fact, len(db.Facts))
	batch := material.NewBatch(s.CaseRoot, db)
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	for _, id := range ids {
		f, ok := byID[id]
		if !ok {
			review.MissingFacts = append(review.MissingFacts, id)
			if review.Problem == nil {
				review.Problem = &materialProblem{
					Code: material.CodeFactMissing, FactID: id,
					Message: fmt.Sprintf("引用事实 %s 不存在", id),
				}
			}
			continue
		}
		a := batch.Assess(f)
		review.Assessments = append(review.Assessments, a)
		review.ByFact[id] = a
		if review.Problem == nil {
			review.Problem = acceptanceProblemFor(a)
		}
	}
	return review
}

func acceptanceProblemFor(a material.Assessment) *materialProblem {
	if a.Acceptance.Allowed {
		return nil
	}
	p := &materialProblem{Code: a.Acceptance.Code, FactID: a.FactID, Assessment: a}
	switch a.Acceptance.Code {
	case material.CodeWithdrawn:
		p.Message = fmt.Sprintf("引用事实 %s 已撤回，不能支持目标达成", a.FactID)
	case material.CodeClueOnly:
		p.Message = fmt.Sprintf("引用事实 %s 是线索（%s），不能支持目标达成：用途受限（线索）", a.FactID, a.Kind)
	case material.CodeEvidenceIntegrity:
		detail := strings.TrimPrefix(a.Acceptance.Reason, "原件校验失败：")
		p.Message = fmt.Sprintf("引用事实 %s 的原件校验失败：%s", a.FactID, detail)
	case material.CodeNoEvidence, material.CodeReferencesOnly:
		p.Message = fmt.Sprintf("引用事实 %s 没有证据，不能支持目标达成：%s", a.FactID, a.Acceptance.Reason)
	default:
		p.Message = fmt.Sprintf("引用事实 %s 不能支持目标达成：%s", a.FactID, a.Acceptance.Reason)
	}
	return p
}

func writeMaterialProblem(w http.ResponseWriter, p *materialProblem, review acceptanceReview) {
	payload := map[string]any{
		"code": p.Code, "error": p.Message, "fact_id": p.FactID,
	}
	if p.Assessment.FactID != "" {
		payload["material"] = p.Assessment
	}
	if len(review.Assessments) > 0 {
		payload["materials"] = review.Assessments
	}
	writeJSON(w, http.StatusBadRequest, payload)
}

func (s *Server) currentAcceptanceSnapshot(goalID string, from []string) acceptanceExpected {
	ids := cleanReceiptFactIDs(from)
	snap := acceptanceExpected{
		GoalID:            goalID,
		GoalRevision:      s.Store.GoalRevision(goalID),
		From:              ids,
		FromClaimVersions: make(map[string]uint64, len(ids)),
		EvidenceDigests:   make(map[string]string),
	}
	if doc, ok := s.Store.Document(store.DocumentTask); ok {
		snap.DocumentRevision = doc.Revision
	}
	if snap.From == nil {
		snap.From = []string{}
	}
	db := s.Store.Snapshot()
	byFact := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		byFact[f.ID] = f
	}
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	for _, id := range ids {
		f, ok := byFact[id]
		if !ok {
			snap.FromClaimVersions[id] = 0
			continue
		}
		snap.FromClaimVersions[id] = f.ClaimVersion
		for _, eid := range f.EvidenceIDs {
			if _, seen := snap.EvidenceDigests[eid]; seen {
				continue
			}
			e, ok := byEvidence[eid]
			if !ok {
				continue
			}
			if digest, readable := observedEvidenceDigest(s.CaseRoot, e); readable {
				snap.EvidenceDigests[eid] = digest
			}
		}
	}
	return snap
}

func observedEvidenceDigest(caseRoot string, e model.Evidence) (string, bool) {
	if strings.TrimSpace(caseRoot) == "" {
		return "", false
	}
	path, err := evidence.Path(caseRoot, e)
	if err != nil {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func acceptanceChanges(expected, current acceptanceExpected, review acceptanceReview, referenced map[string]bool) []acceptanceChange {
	var changes []acceptanceChange
	if expected.GoalID != "" && current.GoalID != "" && expected.GoalID != current.GoalID {
		changes = append(changes, acceptanceChange{
			Kind: "goal_id", From: expected.GoalID, To: current.GoalID,
			Description: "验收读取的是另一个目标",
		})
	}
	if !sameStringList(expected.From, current.From) {
		changes = append(changes, acceptanceChange{
			Kind: "from", From: strings.Join(expected.From, ","), To: strings.Join(current.From, ","),
			Description: "写回引用的事实与验收读取时不同",
		})
	}
	if expected.GoalRevision != current.GoalRevision {
		changes = append(changes, acceptanceChange{
			Kind: "goal_revision",
			From: strconv.FormatUint(expected.GoalRevision, 10), To: strconv.FormatUint(current.GoalRevision, 10),
			Description: fmt.Sprintf("目标修订变化：验收读取时为 v%d，当前为 v%d", expected.GoalRevision, current.GoalRevision),
		})
	}
	if expected.DocumentRevision != current.DocumentRevision {
		changes = append(changes, acceptanceChange{
			Kind: "document_revision",
			From: strconv.FormatUint(expected.DocumentRevision, 10), To: strconv.FormatUint(current.DocumentRevision, 10),
			Description: fmt.Sprintf("任务文档修订变化：验收读取时为 v%d，当前为 v%d", expected.DocumentRevision, current.DocumentRevision),
		})
	}

	factIDs := acceptanceFactIDs(current.From, expected.From)
	for _, id := range factIDs {
		before := expected.FromClaimVersions[id]
		now := current.FromClaimVersions[id]
		if before == now {
			continue
		}
		var desc string
		switch {
		case before == 0:
			desc = fmt.Sprintf("断言在验收读取时不存在或未入账，当前为 v%d", now)
		case now == 0:
			desc = fmt.Sprintf("断言 v%d 在验收读取后不再被引用或已不存在", before)
		default:
			desc = fmt.Sprintf("断言版本变化：验收读取时为 v%d，当前为 v%d", before, now)
		}
		changes = append(changes, acceptanceChange{
			Kind: "claim_version", ID: id,
			From: strconv.FormatUint(before, 10), To: strconv.FormatUint(now, 10),
			Description: desc,
		})
	}

	checks := acceptanceEvidenceChecks(review)
	evidenceIDs := make([]string, 0, len(expected.EvidenceDigests)+len(current.EvidenceDigests))
	seen := map[string]bool{}
	for id := range expected.EvidenceDigests {
		if !seen[id] {
			seen[id] = true
			evidenceIDs = append(evidenceIDs, id)
		}
	}
	for id := range current.EvidenceDigests {
		if !seen[id] {
			seen[id] = true
			evidenceIDs = append(evidenceIDs, id)
		}
	}
	sort.Strings(evidenceIDs)
	for _, id := range evidenceIDs {
		before := expected.EvidenceDigests[id]
		now := current.EvidenceDigests[id]
		if before == now {
			continue
		}
		checksByID := checks[id]
		desc := digestChangeDescription(id, before, now, referenced[id], checksByID)
		changes = append(changes, acceptanceChange{
			Kind: "evidence_digest", ID: id, From: before, To: now, Description: desc,
		})
	}
	return changes
}

func acceptanceFactIDs(lists ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range lists {
		for _, id := range list {
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func sameStringList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func acceptanceEvidenceChecks(review acceptanceReview) map[string][]material.EvidenceCheck {
	out := make(map[string][]material.EvidenceCheck)
	for _, a := range review.Assessments {
		for _, c := range a.Evidence {
			if c.ID == "" {
				continue
			}
			out[c.ID] = append(out[c.ID], c)
		}
	}
	return out
}

func digestChangeDescription(id, before, after string, stillReferenced bool, checks []material.EvidenceCheck) string {
	if !stillReferenced {
		return fmt.Sprintf("验收读取后，引用的事实不再引用该原件（验收读取时摘要 %s）", before)
	}
	failure := ""
	for _, c := range checks {
		switch c.State {
		case material.StateEvidenceAltered:
			failure = "原件校验失败：登记摘要与当前字节不一致"
		case material.StateEvidenceUnreadable:
			failure = "原件读取失败：" + c.Detail
		case material.StateEvidenceMissing:
			failure = "原件不在：" + c.URI
		case material.StateEvidenceNoLedgerRow:
			failure = "原件对应的证据行不在账本里"
		case material.StateEvidenceNoDigest:
			failure = "原件没有保全摘要"
		}
		if failure != "" {
			break
		}
	}
	if failure != "" {
		return fmt.Sprintf("%s（验收读取时摘要 %s，当前摘要 %s）", failure, before, after)
	}
	switch {
	case before == "":
		return fmt.Sprintf("验收读取后新增引用原件，当前摘要 %s", after)
	case after == "":
		return fmt.Sprintf("验收读取时原件摘要为 %s，当前原件不可读取", before)
	default:
		return fmt.Sprintf("原件摘要变化：验收读取时为 %s，当前为 %s", before, after)
	}
}

func referencedEvidenceIDs(db store.DB, from []string) map[string]bool {
	want := make(map[string]bool, len(from))
	for _, id := range from {
		want[id] = true
	}
	out := map[string]bool{}
	for _, f := range db.Facts {
		if !want[f.ID] {
			continue
		}
		for _, eid := range f.EvidenceIDs {
			out[eid] = true
		}
	}
	return out
}
