package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/material"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const maxReceiptItems = 30

const manifestMaterialNote = "充分证据是本次盖章引用的事实；部分材料是账本中不足以支撑结论的记录；操作员排除来自 operator-scope 停止条目。"

const materialReceiptNote = manifestMaterialNote + "验收范围是项目文档里的散文，无法枚举总量：没有数字不表示已覆盖。"

const declaredScopeReceiptNote = manifestMaterialNote + "目标声明了覆盖范围：已观察 %d 项，验收总量未知；covered/untested/total 只是声明范围内已发现的 surface（host × selector × 条件）计数，不是验收比例，也不是整站全部端点；盲区是其中未测的 surface，豁免的 Key 不改变计数。"

const declaredScopeEmptyNote = "已观察 0 项，验收总量未知。目标声明了覆盖范围，但账本里还没有可派生的 surface（host × selector × 条件）；总量未知，先产生带作用域的事实再收口。"

const manifestAnyNote = manifestMaterialNote + "存在性目标：已找到 %d 项有结果；不定义总量。"

const (
	fullMaterialReason      = "原件已登记且带可校验摘要（本次未重算字节）"
	receiptCodeUntested     = "untested"
	receiptCodeExcluded     = "excluded"
	receiptCodeUnattributed = "evidence_unattributed"
)

func (s *Server) coverageReceipt(goalID string, from []string) *model.CoverageReceipt {
	r := &model.CoverageReceipt{
		At:         time.Now(),
		TotalKnown: false,
		Note:       materialReceiptNote,
	}
	if s == nil || s.Store == nil {
		return r
	}
	r.GoalRevision = s.Store.GoalRevision(goalID)
	if doc, ok := s.Store.Document(store.DocumentTask); ok {
		r.ScopeRevision = doc.Revision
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

	from = cleanReceiptFactIDs(from)
	cited := make(map[string]bool, len(from))
	fullTotal, partialTotal := 0, 0
	for _, id := range from {
		cited[id] = true
		f, ok := byFact[id]
		if !ok {
			partialTotal++
			if len(r.Partial) < maxReceiptItems {
				r.Partial = append(r.Partial, model.ReceiptItem{
					Fact: id, Reason: "盖章引用的事实不在当前快照里", ReasonCode: material.CodeFactMissing,
				})
			}
			continue
		}
		full, reason, code := receiptMaterial(f, material.AssessFact(f, byEvidence, nil))
		if !full {
			partialTotal++
			if len(r.Partial) < maxReceiptItems {
				r.Partial = append(r.Partial, model.ReceiptItem{
					Fact: f.ID, Title: f.Title, Reason: withNature(f, reason), ReasonCode: code, FactClaimVersion: f.ClaimVersion,
					ClaimForm: f.ClaimForm, Assumption: material.Assumed(f), AssumptionLabel: assumptionLabelOf(f),
				})
			}
			continue
		}
		fullTotal++
		if len(r.Full) < maxReceiptItems {
			r.Full = append(r.Full, model.ReceiptItem{
				Fact: f.ID, Title: f.Title, Reason: withNature(f, reason), ReasonCode: code, FactClaimVersion: f.ClaimVersion,
				ClaimForm: f.ClaimForm, Assumption: material.Assumed(f), AssumptionLabel: assumptionLabelOf(f),
			})
		}
	}

	for _, f := range db.Facts {
		if f.Unusable() || cited[f.ID] {
			continue
		}
		if len(f.EvidenceIDs) == 0 && len(f.PendingEvidence) == 0 && len(f.Refs) == 0 {
			continue
		}
		full, reason, code := receiptMaterial(f, material.AssessFact(f, byEvidence, nil))
		if full || code == material.CodeNoEvidence {
			continue
		}
		partialTotal++
		if len(r.Partial) < maxReceiptItems {
			r.Partial = append(r.Partial, model.ReceiptItem{
				Fact: f.ID, Title: f.Title, Reason: withNature(f, reason), ReasonCode: code, FactClaimVersion: f.ClaimVersion,
				ClaimForm: f.ClaimForm, Assumption: material.Assumed(f), AssumptionLabel: assumptionLabelOf(f),
			})
		}
	}

	if scope, err := s.readOperatorScope(); err == nil {
		for _, e := range scope.Stops() {
			if len(e.EntityRefs) == 0 {
				continue
			}
			r.Excluded = append(r.Excluded, model.ReceiptExclusion{
				ID:       e.ID,
				At:       e.At,
				Entities: append([]string(nil), e.EntityRefs...),
				Summary:  e.Summary,
			})
		}
	}
	scope, manifest := declaredGoalAcceptance(db.Goals, goalID)
	applyDeclaredCoverage(r, coverage.Build(db), scope, manifest)
	noteTruncatedMaterials(r, fullTotal, partialTotal)
	return r
}

func cleanReceiptFactIDs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func noteTruncatedMaterials(r *model.CoverageReceipt, fullTotal, partialTotal int) {
	var parts []string
	if fullTotal > len(r.Full) {
		parts = append(parts, fmt.Sprintf("充分证据共 %d 项，仅列出前 %d 项，另有 %d 项未逐条列出",
			fullTotal, len(r.Full), fullTotal-len(r.Full)))
	}
	if partialTotal > len(r.Partial) {
		parts = append(parts, fmt.Sprintf("部分材料共 %d 项，仅列出前 %d 项，另有 %d 项未逐条列出",
			partialTotal, len(r.Partial), partialTotal-len(r.Partial)))
	}
	if len(parts) == 0 {
		return
	}
	note := "材料截断：" + strings.Join(parts, "；") + "；完整清单按 /api/facts 查询。"
	if strings.TrimSpace(r.Note) == "" {
		r.Note = note
		return
	}
	r.Note += " " + note
}

func applyDeclaredCoverage(r *model.CoverageReceipt, cov coverage.Coverage, scope *model.GoalCoverage, manifest *model.CoverageManifest) {
	var scopeCells []coverage.Cell
	if scope != nil {
		scopeCells = applyDeclaredScope(r, cov, scope)
	}
	if manifest == nil {
		return
	}
	switch manifest.Mode {
	case model.CoverageModeAll:
		applyManifestAll(r, cov, manifest)
	case model.CoverageModeAny:
		cells := scopeCells
		if scope == nil {
			cells = cov.Cells
		}
		applyManifestAny(r, manifest, cells)
	}
}

func applyDeclaredScope(r *model.CoverageReceipt, cov coverage.Coverage, scope *model.GoalCoverage) []coverage.Cell {
	cells := filterCoverageCells(cov.Cells, scope)
	r.ObservedCells = len(cells)
	if len(cells) == 0 {
		r.TotalKnown = false
		r.Note = declaredScopeEmptyNote
		return cells
	}
	tested, blind := 0, make([]coverage.Cell, 0, len(cells))
	for _, c := range cells {
		if c.Tested {
			tested++
			continue
		}
		blind = append(blind, c)
	}
	r.TotalKnown = false
	r.Covered = tested
	r.Untested = len(blind)
	r.Total = len(cells)
	r.Note = fmt.Sprintf(declaredScopeReceiptNote, len(cells))
	for i, c := range blind {
		if i >= maxReceiptItems {
			r.BlindSpots = append(r.BlindSpots, model.ReceiptItem{
				Reason:     fmt.Sprintf("另有 %d 个未测 surface 未逐条列出；补测或缩小声明的覆盖范围后再收口", len(blind)-maxReceiptItems),
				ReasonCode: receiptCodeUntested,
			})
			break
		}
		r.BlindSpots = append(r.BlindSpots, model.ReceiptItem{
			Key:        c.Key,
			Title:      strings.TrimSpace(c.Host + " " + c.Selector + " " + c.Condition),
			Reason:     "未测",
			ReasonCode: receiptCodeUntested,
		})
	}
	return cells
}

func applyManifestAll(r *model.CoverageReceipt, cov coverage.Coverage, manifest *model.CoverageManifest) {
	m := &model.ManifestReceipt{
		Mode:     model.CoverageModeAll,
		Source:   manifest.Source,
		Revision: manifest.Revision,
		Total:    len(manifest.Members),
	}
	for _, mem := range manifest.Members {
		if exc := manifestExclusion(manifest, mem.Key); exc != nil {
			m.Exclusions = append(m.Exclusions, model.ReceiptItem{
				Key: mem.Key, Title: memberTitle(mem), Status: model.ReceiptExcluded, Reason: exc.Reason,
				ReasonCode: receiptCodeExcluded,
			})
			m.Excluded++
			continue
		}
		if it, ok := observedMemberRow(cov, mem); ok {
			m.Items = append(m.Items, it)
			m.Observed++
			continue
		}
		if it, ok := unattributedMemberRow(cov, mem); ok {
			m.Items = append(m.Items, it)
			m.Unattributed++
			continue
		}
		m.Items = append(m.Items, model.ReceiptItem{
			Key: mem.Key, Title: memberTitle(mem), Status: model.ReceiptMissing, Reason: "缺证据",
			ReasonCode: material.CodeNoEvidence,
		})
		m.Missing++
	}
	r.Manifest = m
	r.TotalKnown = true
	r.Total = m.Total
	r.Covered = m.Observed
	r.Untested = m.Missing + m.Unattributed
	r.Note = manifestAllNote(m)
}

func applyManifestAny(r *model.CoverageReceipt, manifest *model.CoverageManifest, cells []coverage.Cell) {
	m := &model.ManifestReceipt{
		Mode:     model.CoverageModeAny,
		Source:   manifest.Source,
		Revision: manifest.Revision,
	}
	for _, c := range cells {
		if !c.Tested || len(c.Observations) == 0 {
			continue
		}
		m.Observed++
		if len(m.Items) >= maxReceiptItems {
			continue
		}
		m.Items = append(m.Items, model.ReceiptItem{
			Key:              c.Key,
			Title:            strings.TrimSpace(c.Host + " " + c.Selector + " " + c.Condition),
			Status:           model.ReceiptObserved,
			Fact:             c.Fact,
			FactClaimVersion: c.ClaimVersion,
			EvidenceIDs:      append([]string(nil), c.EvidenceIDs...),
			Reason:           "有结果",
			ReasonCode:       material.CodeRegistered,
		})
	}
	m.Satisfied = m.Observed > 0
	r.Manifest = m
	r.TotalKnown = false
	r.Total = 0
	r.Note = fmt.Sprintf(manifestAnyNote, m.Observed)
}

func memberTitle(mem model.CoverageMember) string {
	if t := strings.TrimSpace(mem.Label); t != "" {
		return t
	}
	return mem.Key
}

func manifestExclusion(manifest *model.CoverageManifest, key string) *model.CoverageExclusion {
	for i := range manifest.Excluded {
		if manifest.Excluded[i].Key == key {
			return &manifest.Excluded[i]
		}
	}
	return nil
}

func observedMemberRow(cov coverage.Coverage, mem model.CoverageMember) (model.ReceiptItem, bool) {
	var best *coverage.Cell
	for i := range cov.Cells {
		c := cov.Cells[i]
		if !c.Tested || len(c.Observations) == 0 {
			continue
		}
		if c.Host+"|"+c.SelectorKind+"|"+c.Selector != mem.Key {
			continue
		}
		if mem.Condition != "" && c.Condition != mem.Condition {
			continue
		}
		if best == nil || c.LastSeen.After(best.LastSeen) || (c.LastSeen.Equal(best.LastSeen) && c.Key < best.Key) {
			best = &cov.Cells[i]
		}
	}
	if best == nil {
		return model.ReceiptItem{}, false
	}
	return model.ReceiptItem{
		Key:              mem.Key,
		Title:            memberTitle(mem),
		Status:           model.ReceiptObserved,
		Fact:             best.Fact,
		FactClaimVersion: best.ClaimVersion,
		EvidenceIDs:      append([]string(nil), best.EvidenceIDs...),
		Reason:           "有结果",
		ReasonCode:       material.CodeRegistered,
	}, true
}

func unattributedMemberRow(cov coverage.Coverage, mem model.CoverageMember) (model.ReceiptItem, bool) {
	for _, u := range cov.Unattributed {
		if u.Host+"|"+u.SelectorKind+"|"+u.Selector != mem.Key {
			continue
		}
		if mem.Condition != "" && !conditionLabelListed(u.Conditions, mem.Condition) {
			continue
		}
		return model.ReceiptItem{
			Key:              mem.Key,
			Title:            memberTitle(mem),
			Status:           model.ReceiptUnattributed,
			Fact:             u.Fact,
			FactClaimVersion: u.ClaimVersion,
			EvidenceIDs:      append([]string(nil), u.EvidenceIDs...),
			Reason:           "缺可归属证据",
			ReasonCode:       receiptCodeUnattributed,
		}, true
	}
	return model.ReceiptItem{}, false
}

func conditionLabelListed(conditions []string, wanted string) bool {
	for _, c := range conditions {
		if c == wanted {
			return true
		}
	}
	return false
}

func manifestAllNote(m *model.ManifestReceipt) string {
	note := "清单验收：有结果 " + strconv.Itoa(m.Observed) + " / 共 " + strconv.Itoa(m.Total) + " 项"
	if m.Missing > 0 {
		note += "；缺证据 " + strconv.Itoa(m.Missing)
	}
	if m.Unattributed > 0 {
		note += "；缺可归属证据 " + strconv.Itoa(m.Unattributed)
	}
	if m.Excluded > 0 {
		note += "；已排除 " + strconv.Itoa(m.Excluded)
	}
	return note + "。" + manifestMaterialNote
}

func declaredGoalAcceptance(goals []model.Goal, goalID string) (*model.GoalCoverage, *model.CoverageManifest) {
	for i := range goals {
		if goals[i].ID == goalID {
			return goals[i].CoverageScope, goals[i].CoverageManifest
		}
	}
	return nil, nil
}

func filterCoverageCells(cells []coverage.Cell, scope *model.GoalCoverage) []coverage.Cell {
	hosts := make(map[string]bool, len(scope.Hosts))
	for _, h := range scope.Hosts {
		hosts[normalizeHost(h)] = true
	}
	prefixes := make([]string, 0, len(scope.PathPrefixes))
	for _, p := range scope.PathPrefixes {
		if p = strings.TrimSpace(p); p != "" {
			prefixes = append(prefixes, p)
		}
	}
	conds := make([]string, 0, len(scope.Conditions))
	for _, c := range scope.Conditions {
		if c = strings.TrimSpace(c); c != "" {
			conds = append(conds, c)
		}
	}

	out := make([]coverage.Cell, 0, len(cells))
	seen := make(map[string]bool, len(cells))
	for _, c := range cells {
		if seen[c.Key] {
			continue
		}
		if len(hosts) > 0 && !hosts[normalizeHost(c.Host)] {
			continue
		}
		if len(prefixes) > 0 && !hasAnyPrefix(c.Selector, prefixes) {
			continue
		}
		if len(conds) > 0 && !conditionInCell(c.Condition, conds) {
			continue
		}
		seen[c.Key] = true
		out = append(out, c)
	}
	return out
}

func normalizeHost(h string) string {
	h = strings.TrimSpace(h)
	return strings.TrimSpace(strings.TrimPrefix(h, "host:"))
}

func hasAnyPrefix(selector string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(selector, p) {
			return true
		}
	}
	return false
}

func conditionInCell(label string, wanted []string) bool {
	for _, w := range wanted {
		if label == w || strings.Contains(label, w) {
			return true
		}
	}
	return false
}

const (
	refsOnlyPartialReason = "只有引用，没有可核对的原件"
	refsAlsoPartialReason = "另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）"
)

func partialReason(f model.Fact, byEvidence map[string]model.Evidence) string {
	full, reason, _ := receiptMaterial(f, material.AssessFact(f, byEvidence, nil))
	if full {
		return ""
	}
	return reason
}

func receiptMaterial(f model.Fact, a material.Assessment) (full bool, reason string, code string) {
	if a.Coverage.Allowed {
		return true, fullMaterialReason, a.Coverage.Code
	}
	code = a.Coverage.Code
	if code == "" {
		code = a.Acceptance.Code
	}
	switch code {
	case material.CodeClueOnly:
		reason = "线索（" + f.Kind + "），不是结论"
	case material.CodeReferencesOnly:
		reason = refsOnlyPartialReason
	case material.CodeReferencesAlso:
		reason = refsAlsoPartialReason
	case material.CodeEvidencePending:
		if len(f.EvidenceIDs) == 0 {
			reason = "声明了原件但未确认登记（可能尚未收口或保全未成功；具体未登记项未记录）"
		} else {
			reason = "声明原件未完整保全（具体未登记项未记录）"
		}
	case material.CodeEvidenceMissing:
		reason = missingEvidenceReason(a)
	case material.CodeNoEvidence:
		reason = "没有可核对的原件"
	case material.CodeWithdrawn:
		reason = "事实已撤回，不纳入覆盖材料"
	default:
		reason = a.Coverage.Reason
	}
	if len(f.Refs) > 0 && code != material.CodeReferencesOnly && code != material.CodeReferencesAlso {
		reason += "；" + refsAlsoPartialReason
	}
	return false, reason, code
}

func assumptionLabelOf(f model.Fact) string {
	if !material.Assumed(f) {
		return ""
	}
	if f.ClaimForm == model.ClaimFormHypothesis {
		return "明确标为假设（推断），不是已观察到的结果"
	}
	return "作者声明为推断（" + model.AssumptionLabel + "），不是已观察到的结果"
}

func withNature(f model.Fact, reason string) string {
	label := assumptionLabelOf(f)
	if label == "" {
		return reason
	}
	if strings.TrimSpace(reason) == "" {
		return label
	}
	return reason + "；" + label
}

func missingEvidenceReason(a material.Assessment) string {
	for _, c := range a.Evidence {
		switch c.State {
		case material.StateEvidenceNoLedgerRow:
			return "引用的证据行不在账本里"
		case material.StateEvidenceNoDigest:
			return "原件没有保全摘要，不能复核"
		case material.StateEvidenceMissing:
			return "原件不在：" + c.URI
		case material.StateEvidenceUnreadable:
			return "原件无法读取：" + c.Detail
		}
	}
	return "原件不完整，不能复核"
}
