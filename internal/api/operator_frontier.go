package api

import (
	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	operatorPremiseLimit = 4
)

type operatorPremiseIssue struct {
	FactID string `json:"fact_id"`
	Reason string `json:"reason"`
}

type operatorFrontierItem struct {
	board.FrontierItem
	StoppedBy            string                 `json:"stopped_by,omitempty"`
	PremiseIssues        []operatorPremiseIssue `json:"premise_issues,omitempty"`
	OmittedPremiseIssues int                    `json:"omitted_premise_issues,omitempty"`
	NoEvidenceFacts      []string               `json:"no_evidence_facts,omitempty"`
}

func (s *Server) operatorFrontier(db store.DB, frontier []board.FrontierItem) []operatorFrontierItem {
	intents := make(map[string]model.Intent, len(db.Intents))
	for _, in := range db.Intents {
		intents[in.ID] = in
	}
	facts := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		facts[f.ID] = f
	}
	out := make([]operatorFrontierItem, 0, len(frontier))
	appendRow := func(f board.FrontierItem, in model.Intent) {
		row := operatorFrontierItem{FrontierItem: f, StoppedBy: in.StoppedBy}
		for _, id := range in.FromFactIDs {
			fact, ok := facts[id]
			if !ok {
				row.PremiseIssues = appendLimitedPremiseIssue(row.PremiseIssues, &row.OmittedPremiseIssues,
					operatorPremiseIssue{FactID: id, Reason: "挂载记录不存在"})
				continue
			}
			if fact.Unusable() {
				row.PremiseIssues = appendLimitedPremiseIssue(row.PremiseIssues, &row.OmittedPremiseIssues,
					operatorPremiseIssue{FactID: id, Reason: "事实已撤回"})
			}
			if len(fact.EvidenceIDs) == 0 && len(row.NoEvidenceFacts) < operatorPremiseLimit {
				row.NoEvidenceFacts = append(row.NoEvidenceFacts, id)
			}
		}
		out = append(out, row)
	}
	for _, f := range frontier {
		appendRow(f, intents[f.ID])
	}
	return out
}

func appendLimitedPremiseIssue(rows []operatorPremiseIssue, omitted *int, issue operatorPremiseIssue) []operatorPremiseIssue {
	if len(rows) == operatorPremiseLimit {
		*omitted++
		return rows
	}
	return append(rows, issue)
}
