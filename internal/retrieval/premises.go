package retrieval

import (
	"fmt"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	PremiseStateCurrent        = "current"
	PremiseStateChanged        = "changed"
	PremiseStateWithdrawn      = "withdrawn"
	PremiseStateMissingFact    = "missing_fact"
	PremiseStateMissingVersion = "missing_version"
)

type ComparePremise struct {
	FactID              string `json:"fact_id"`
	ClaimVersion        uint64 `json:"claim_version"`
	CurrentClaimVersion uint64 `json:"current_claim_version,omitempty"`
	State               string `json:"state"`
	Note                string `json:"note,omitempty"`
}

func premiseList(f model.Fact) (bool, []model.Premise) {
	recorded := f.PremisesRecorded || len(f.Premises) > 0
	return recorded, model.CanonicalPremises(f.Premises)
}

func comparePremiseSelections(leftID, rightID string, left, right *CompareSide) map[string]*model.Fact {
	if left == nil || right == nil {
		return nil
	}
	if leftID != rightID {
		return map[string]*model.Fact{leftID: left.Assertion, rightID: right.Assertion}
	}
	if left.ClaimVersion != right.ClaimVersion {
		return map[string]*model.Fact{leftID: nil}
	}
	return map[string]*model.Fact{leftID: left.Assertion}
}

func attachSidePremises(s *store.Store, side *CompareSide, facts map[string]model.Fact) {
	if side == nil {
		return
	}
	if side.Premises == nil {
		side.Premises = []ComparePremise{}
	}
	if side.Assertion == nil {
		side.PremisesNote = "所选断言版本内容未知，无法读取它声明的推导前提。"
		return
	}
	recorded, list := premiseList(*side.Assertion)
	side.PremisesRecorded = recorded
	if !recorded {
		side.PremisesNote = "未记录推导依据（premises 未记录）：无法判断这条断言依赖哪些事实与版本，不按时间、摘要或运行关系补写。"
		return
	}
	if len(list) == 0 {
		side.PremisesNote = "作者显式声明没有前提（premises 已记录为空列表）。"
		return
	}
	side.PremisesNote = "直接前提按声明记录保留引用时版本；当前版本不同处单独标出，不改绑最新版。"
	for _, p := range list {
		cp := ComparePremise{FactID: p.FactID, ClaimVersion: p.ClaimVersion}
		cur, ok := facts[p.FactID]
		if !ok {
			cp.State = PremiseStateMissingFact
			cp.Note = "账本中找不到该前提事实；引用仍保留，但无法核对内容"
			side.Premises = append(side.Premises, cp)
			continue
		}
		cp.CurrentClaimVersion = cur.ClaimVersion
		versionFact := cur
		versionExists := cur.ClaimVersion == p.ClaimVersion
		if s != nil {
			if historical, exists := s.FactAtClaim(p.FactID, p.ClaimVersion); exists {
				versionFact = historical
				versionExists = true
			}
		}
		switch {
		case !versionExists:
			cp.State = PremiseStateMissingVersion
			cp.Note = fmt.Sprintf("引用时版本 v%d 不在账本当前记录或历史中（当前 v%d）；无法读取引用版本内容", p.ClaimVersion, cur.ClaimVersion)
		case versionFact.Withdrawn():
			cp.State = PremiseStateWithdrawn
			cp.Note = fmt.Sprintf("该前提事实的引用断言 v%d 已撤回（当前 v%d）；引用原样保留，但不能当作当前依据", p.ClaimVersion, cur.ClaimVersion)
		case cur.ClaimVersion != p.ClaimVersion:
			cp.State = PremiseStateChanged
			cp.Note = fmt.Sprintf("引用时是 v%d；当前已到 v%d（保留引用版本，不改绑最新版）", p.ClaimVersion, cur.ClaimVersion)
		default:
			cp.State = PremiseStateCurrent
		}
		side.Premises = append(side.Premises, cp)
	}
}
