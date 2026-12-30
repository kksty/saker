package ledger

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type PremiseBatch struct {
	declarationIDs map[string]bool
	sourceRefs     map[string]bool
	createdFactIDs map[string]bool
}

func NewPremiseBatch(facts []DeclaredFact) *PremiseBatch {
	b := &PremiseBatch{
		declarationIDs: map[string]bool{},
		sourceRefs:     map[string]bool{},
		createdFactIDs: map[string]bool{},
	}
	for _, df := range facts {
		if id := strings.TrimSpace(df.DeclarationID); id != "" {
			b.declarationIDs[id] = true
		}
		if ref := strings.TrimSpace(df.SourceRef); ref != "" {
			b.sourceRefs[ref] = true
		}
	}
	return b
}

func (b *PremiseBatch) NoteCreated(factID string) {
	if b == nil || strings.TrimSpace(factID) == "" {
		return
	}
	b.createdFactIDs[factID] = true
}

func (b *PremiseBatch) matchesIdentity(id string) bool {
	if b == nil {
		return false
	}
	id = strings.TrimSpace(id)
	return id != "" && (b.declarationIDs[id] || b.sourceRefs[id])
}

func (b *PremiseBatch) matchesFact(f model.Fact) bool {
	if b == nil {
		return false
	}
	return b.createdFactIDs[f.ID] || b.matchesIdentity(f.DeclarationID) || b.matchesIdentity(f.SourceRef)
}

func premiseHistoryWarning(fact model.Fact, p model.Premise) string {
	return fmt.Sprintf(
		"premises 引用 %s「%s」的历史断言 v%d；该事实当前已到 v%d，已保留引用时版本，不改绑最新版",
		p.FactID, clipRunes(fact.Title, 60), p.ClaimVersion, fact.ClaimVersion)
}

func unchangedPremiseWarnings(st *store.Store, existing model.Fact, df DeclaredFact) []string {
	if st == nil || !df.PremisesSet || len(df.Premises) == 0 {
		return nil
	}
	var warnings []string
	for _, p := range df.Premises {
		if p.FactID == existing.ID {
			continue
		}
		fact, ok := st.FactByID(p.FactID)
		if !ok || fact.ClaimVersion == p.ClaimVersion {
			continue
		}
		if _, ok := st.FactAtClaim(p.FactID, p.ClaimVersion); !ok {
			continue
		}
		warnings = append(warnings, premiseHistoryWarning(fact, p))
	}
	return warnings
}

func validatePremiseRefs(st *store.Store, df DeclaredFact, existing model.Fact, found bool, batch *PremiseBatch) ([]string, error) {
	if !df.PremisesSet || len(df.Premises) == 0 {
		return nil, nil
	}
	var warnings []string
	for _, p := range df.Premises {
		if found && p.FactID == existing.ID {
			return warnings, fmt.Errorf(
				"%w：premises 不能引用自身 %s（包括其任意历史版本 v%d）；请只列出本条断言实际使用的外部前提",
				ErrInvalidDeclaration, p.FactID, p.ClaimVersion)
		}
		fact, ok := st.FactByID(p.FactID)
		if !ok {
			if batch != nil && (batch.createdFactIDs[p.FactID] || batch.matchesIdentity(p.FactID)) {
				return warnings, fmt.Errorf(
					"%w：premises 引用 %s 的 v%d 属于本批新增/更正的声明，尚未落账，同批互引不能作为前提；请先让该事实落账，再用新一批声明引用（不会改绑最新版）",
					ErrInvalidDeclaration, p.FactID, p.ClaimVersion)
			}
			return warnings, fmt.Errorf(
				"%w：premises 引用的事实 %s 不存在（同项目内找不到该 fact_id，版本 v%d）；不会按声明身份或最新版改绑，请改用已落账的 fact_id",
				ErrInvalidDeclaration, p.FactID, p.ClaimVersion)
		}
		if fact.Withdrawn() {
			return warnings, fmt.Errorf(
				"%w：premises 引用 %s 的 v%d，但该事实当前已撤回（断言 v%d），不可作为前提；请引用未撤回的事实，或更正后重试",
				ErrInvalidDeclaration, p.FactID, p.ClaimVersion, fact.ClaimVersion)
		}
		if batch != nil && batch.matchesFact(fact) {
			return warnings, fmt.Errorf(
				"%w：premises 引用 %s 的 v%d 属于本批新增/更正的声明，同批互引不能作为前提；请拆分批次后重试（不会改绑最新版）",
				ErrInvalidDeclaration, p.FactID, p.ClaimVersion)
		}
		if fact.ClaimVersion == p.ClaimVersion {
			continue
		}
		if _, ok := st.FactAtClaim(p.FactID, p.ClaimVersion); !ok {
			return warnings, fmt.Errorf(
				"%w：premises 引用 %s 的断言版本 v%d 不存在（该事实当前 v%d，已存在版本：%s）；请改为实际存在的版本，不会改绑最新版",
				ErrInvalidDeclaration, p.FactID, p.ClaimVersion, fact.ClaimVersion, knownClaimVersions(st, p.FactID, fact.ClaimVersion))
		}
		warnings = append(warnings, premiseHistoryWarning(fact, p))
	}
	return warnings, nil
}

func knownClaimVersions(st *store.Store, factID string, current uint64) string {
	seen := map[uint64]bool{current: true}
	if entries, ok := st.FactClaimEntries(factID); ok {
		for _, e := range entries {
			if e.Version > 0 {
				seen[e.Version] = true
			}
		}
	}
	versions := make([]uint64, 0, len(seen))
	for v := range seen {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	parts := make([]string, 0, len(versions))
	for _, v := range versions {
		parts = append(parts, fmt.Sprintf("v%d", v))
	}
	return strings.Join(parts, "、")
}
