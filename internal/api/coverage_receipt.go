package api

// The coverage receipt written with a goal stamp.
//
// A boolean "met" says the operator or commander accepted the endpoint; it does
// not say what the acceptance rested on. This receipt records the material the
// ledger and the operator's own scope file can account for, in three buckets:
//
//   - full: facts cited by the stamp whose originals are present and verify;
//   - partial: material that exists but cannot support a conclusion (a citation
//     with no bytes, declared evidence that never settled, an original whose
//     digest no longer matches, or a clue with evidence);
//   - excluded: operator-scope stop entries that explicitly removed entities.
//
// It deliberately does not invent a denominator. The acceptance question has
// three honest answers, and the receipt picks the one the goal allows:
//
//   - a goal with a mode=all manifest gets the per-member ManifestReceipt:
//     observed / missing / unattributed / excluded over the member list, and
//     TotalKnown=true with the members as the only denominator;
//   - a goal with a mode=any manifest gets "found N cells with a result;
//     no total is defined" — satisfied is an existence answer, not a ratio;
//   - a goal with only a declared CoverageScope keeps TotalKnown=false and
//     gets the discovered-surface counters (covered/untested/total) plus
//     ObservedCells — counts of what was found, never an acceptance ratio;
//   - a goal with prose scope only stays the material census: TotalKnown=false,
//     Total=0, and no surface counters are invented.
//
// The goal's document revision and the scope document revision are recorded so
// a later reader can tell which text was accepted.

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// maxReceiptItems bounds one receipt list. The lists are evidence, not a dump;
// a truncated list says how many were left out and stays queryable by fact id.
const maxReceiptItems = 30

// manifestMaterialNote is the material explanation appended to every manifest
// note: the buckets below the counters stay material, not verdicts.
const manifestMaterialNote = "充分证据是本次盖章引用的事实；部分材料是账本中不足以支撑结论的记录；操作员排除来自 operator-scope 停止条目。"

// materialReceiptNote is the honest baseline for a goal whose acceptance range
// is prose: the receipt can list material, but it cannot name a denominator.
const materialReceiptNote = manifestMaterialNote + "验收范围是项目文档里的散文，无法枚举总量：没有数字不表示已覆盖。"

// declaredScopeReceiptNote is used iff the goal declared a CoverageScope and
// saved no manifest. The denominator stays unknown; the counters describe the
// discovered surface inside that declared range — not every endpoint on the
// target, not an acceptance ratio.
const declaredScopeReceiptNote = manifestMaterialNote + "目标声明了覆盖范围：已观察 %d 项，验收总量未知；covered/untested/total 只是声明范围内已发现的 surface（host × selector × 条件）计数，不是验收比例，也不是整站全部端点；盲区是其中未测的 surface，豁免的 Key 不改变计数。"

// declaredScopeEmptyNote is the declared range with no derivable surface: an
// empty projection must not pass as complete.
const declaredScopeEmptyNote = "已观察 0 项，验收总量未知。目标声明了覆盖范围，但账本里还没有可派生的 surface（host × selector × 条件）；总量未知，先产生带作用域的事实再收口。"

// manifestAnyNote is the existence answer: found N, no total defined.
const manifestAnyNote = manifestMaterialNote + "存在性目标：已找到 %d 项有结果；不定义总量。"

// coverageReceipt snapshots the material buckets for one goal stamp, the
// per-member manifest answer when the goal saved an acceptance manifest, and
// the surface-cell counters when the goal declared a CoverageScope. The
// projection is built once and handed to both.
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
	if doc, ok := s.Store.Document(store.DocumentScope); ok {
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

	cited := make(map[string]bool, len(from))
	for _, id := range from {
		cited[id] = true
		f, ok := byFact[id]
		if !ok {
			r.Partial = append(r.Partial, model.ReceiptItem{Fact: id, Reason: "盖章引用的事实不在当前快照里"})
			continue
		}
		// A cited fact is not "full material" merely because the goal names it.
		// The same evidence rule as the rest of the receipt applies: registered
		// originals must be verifiable, and an unconfirmed declaration path set
		// keeps the item partial instead of being called complete.
		reason := partialReason(f, byEvidence)
		if reason == "" && len(f.EvidenceIDs) == 0 {
			reason = "没有可核对的原件"
		}
		if reason != "" {
			if len(r.Partial) < maxReceiptItems {
				r.Partial = append(r.Partial, model.ReceiptItem{Fact: f.ID, Title: f.Title, Reason: reason})
			}
			continue
		}
		if len(r.Full) < maxReceiptItems {
			r.Full = append(r.Full, model.ReceiptItem{Fact: f.ID, Title: f.Title, Reason: "原件已登记且带可校验摘要（本次未重算字节）"})
		}
	}

	for _, f := range db.Facts {
		if f.Unusable() || cited[f.ID] {
			continue
		}
		reason := partialReason(f, byEvidence)
		if reason == "" {
			continue
		}
		if len(r.Partial) >= maxReceiptItems {
			r.Partial = append(r.Partial, model.ReceiptItem{Reason: fmt.Sprintf("其余材料未逐条列出；完整清单按 /api/facts?intent=%s 查询", f.IntentID)})
			break
		}
		r.Partial = append(r.Partial, model.ReceiptItem{Fact: f.ID, Title: f.Title, Reason: reason})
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
	return r
}

// applyDeclaredCoverage fills the scope counters and/or the manifest answer
// from one coverage projection. A declared scope always fills its section
// first — its blind spots feed the universal stop line whether or not the
// goal also carries a manifest — and the manifest answer then overrides the
// top-level counters and note per its mode. No manifest and no scope leaves
// the receipt the material census it already is.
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

// applyDeclaredScope fills the discovered-surface counters and blind spots for
// a declared range, and returns the cells inside that range for reuse. The
// range is prose-adjacent operator input, not an enumerable list, so
// TotalKnown stays false even when cells were found: covered/untested/total
// are counts of what the ledger discovered, never an acceptance ratio, and
// ObservedCells is the "已观察 N 项" glance.
func applyDeclaredScope(r *model.CoverageReceipt, cov coverage.Coverage, scope *model.GoalCoverage) []coverage.Cell {
	cells := filterCoverageCells(cov.Cells, scope)
	r.ObservedCells = len(cells)
	if len(cells) == 0 {
		// A declared range with no derivable surface is not "0/0 covered":
		// the ledger has not discovered an endpoint in that range yet, so the
		// honest answer stays total-unknown and the stop line has nothing to
		// judge. It must not silently pass as a fully covered scope.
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
				Reason: fmt.Sprintf("另有 %d 个未测 surface 未逐条列出；补测或缩小声明的覆盖范围后再收口", len(blind)-maxReceiptItems),
			})
			break
		}
		r.BlindSpots = append(r.BlindSpots, model.ReceiptItem{
			Key:    c.Key,
			Title:  strings.TrimSpace(c.Host + " " + c.Selector + " " + c.Condition),
			Reason: "未测",
		})
	}
	return cells
}

// applyManifestAll answers the manifest member by member. A member is observed
// only through an attributable observation — one result pointing at the
// original that supports it; material without such an observation is
// unattributed; nothing recorded is missing; a manifest exclusion keeps its
// place with its reason. Zero-record members keep their slots: the list is the
// denominator, not a summary of what happened to be found. The scope section's
// ObservedCells and blind spots (filled earlier by applyDeclaredScope) are
// left untouched — the manifest overrides only the top-level counters and
// note.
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
		})
		m.Missing++
	}
	r.Manifest = m
	// The member list is the acceptance denominator; the excluded members are
	// excused, not untested.
	r.TotalKnown = true
	r.Total = m.Total
	r.Covered = m.Observed
	r.Untested = m.Missing + m.Unattributed
	r.Note = manifestAllNote(m)
}

// applyManifestAny answers the existence question: did the work find any cell
// with an attributable result. cells is the search range — the scope-filtered
// cells when a scope was declared (already computed by applyDeclaredScope),
// otherwise every discovered cell. No total is defined either way: the scope
// section's discovered counters and blind spots stay, and the top-level
// TotalKnown/Total say "unknown" rather than inventing 1/N.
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
		})
	}
	m.Satisfied = m.Observed > 0
	r.Manifest = m
	// An existence goal defines no total: no 1/N is invented from the cells
	// that happened to be discovered.
	r.TotalKnown = false
	r.Total = 0
	r.Note = fmt.Sprintf(manifestAnyNote, m.Observed)
}

// memberTitle is the display name of one manifest member: the writer's label
// when given, otherwise the key itself.
func memberTitle(mem model.CoverageMember) string {
	if t := strings.TrimSpace(mem.Label); t != "" {
		return t
	}
	return mem.Key
}

// manifestExclusion returns the manifest's own exclusion for one key.
func manifestExclusion(manifest *model.CoverageManifest, key string) *model.CoverageExclusion {
	for i := range manifest.Excluded {
		if manifest.Excluded[i].Key == key {
			return &manifest.Excluded[i]
		}
	}
	return nil
}

// observedMemberRow turns a member's best tested cell into its receipt row.
// Only cells carrying an attributable observation count; the newest one wins
// (cell key breaks exact ties), and the row's EvidenceIDs are that single
// observation's own originals — never a union across observations.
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
	}, true
}

// unattributedMemberRow matches a member against the projection's
// unattributed material: originals exist but no condition-level result can be
// tied to one of them. The projection list is already sorted, so the first
// match is the stable one.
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
		}, true
	}
	return model.ReceiptItem{}, false
}

// conditionLabelListed reports whether one recorded condition label appears in
// an unattributed entry's condition list.
func conditionLabelListed(conditions []string, wanted string) bool {
	for _, c := range conditions {
		if c == wanted {
			return true
		}
	}
	return false
}

// manifestAllNote states the member counters in one line; zero-count clauses
// are left out rather than reported as 0.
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

// declaredGoalAcceptance returns the declared scope and saved manifest of one
// goal, either of which may be nil.
func declaredGoalAcceptance(goals []model.Goal, goalID string) (*model.GoalCoverage, *model.CoverageManifest) {
	for i := range goals {
		if goals[i].ID == goalID {
			return goals[i].CoverageScope, goals[i].CoverageManifest
		}
	}
	return nil, nil
}

// filterCoverageCells keeps the cells inside the declared surface. Every list is
// an OR-set; the lists are ANDed. Empty means "not declared", never "match
// nothing". Matching reads recorded strings only: host with an optional
// "host:" prefix, selector prefixes, and condition labels (the scope may name
// the whole label or just its auth value).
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
		// One row per cell key: a repeated observation is the same surface,
		// not a second denominator slot.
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

// conditionInCell matches the recorded condition label against a declared
// condition. The scope may spell the label exactly ("auth=anonymous") or only
// its auth value ("anonymous"); no other interpretation is invented.
func conditionInCell(label string, wanted []string) bool {
	for _, w := range wanted {
		if label == w || strings.Contains(label, w) {
			return true
		}
	}
	return false
}

// refsOnlyPartialReason / refsAlsoPartialReason name the gap left by citations
// that have no registered original (a missing file, a URL, an artifact id).
// Refs are never evidence, so any fact carrying them is partial material even
// when its registered evidence rows are verifiable: "full" means every
// declared citation has a verifiable registered original and nothing is
// pending. There are two wordings because a ref-only fact has no other
// material at all, while a fact with registered evidence (or another gap) has
// these citations *besides* what is already listed.
const (
	refsOnlyPartialReason = "只有引用，没有可核对的原件"
	refsAlsoPartialReason = "另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）"
)

// partialReason says why one fact is only partial material, or "" when it is
// not material this receipt classifies (or is full material: every registered
// evidence row is verifiable, no retained declaration set is unconfirmed, no
// citation lacks an original, and the kind can support a conclusion). It reads
// recorded fields only: the registered evidence rows, the retained
// resolvable-file declaration set (PendingEvidence), and the refs.
func partialReason(f model.Fact, byEvidence map[string]model.Evidence) string {
	refs := len(f.Refs) > 0
	withRefs := func(reason string) string {
		if !refs {
			return reason
		}
		if reason == "" {
			return refsAlsoPartialReason
		}
		return reason + "；" + refsAlsoPartialReason
	}
	if len(f.EvidenceIDs) == 0 {
		if len(f.PendingEvidence) > 0 {
			return withRefs("声明了原件但未确认登记（可能尚未收口或保全未成功；具体未登记项未记录）")
		}
		if refs {
			return refsOnlyPartialReason
		}
		return ""
	}
	for _, id := range f.EvidenceIDs {
		e, ok := byEvidence[id]
		if !ok {
			return withRefs("引用的证据行不在账本里")
		}
		if !store.EvidenceVerifiable(e) {
			return withRefs("原件没有保全摘要，不能复核")
		}
	}
	if len(f.PendingEvidence) > 0 {
		return withRefs("声明原件未完整保全（具体未登记项未记录）")
	}
	if !model.ReviewableKind(f.Kind) {
		// A clue with a verified original is still a clue: material to read,
		// not a conclusion the goal can rest on.
		clue := "线索（" + f.Kind + "），不是结论"
		if refs {
			return clue + "；" + refsAlsoPartialReason
		}
		return clue
	}
	return withRefs("")
}
