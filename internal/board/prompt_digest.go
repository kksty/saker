package board

type PromptDigest struct {
	Note         string        `json:"note"`
	Bounded      []PromptBound `json:"bounded_lists"`
	IntentsQuery string        `json:"intents_query,omitempty"`
	FactsQuery   string        `json:"facts_query,omitempty"`
	ChangesQuery string        `json:"changes_query,omitempty"`
	GraphQuery   string        `json:"graph_query,omitempty"`
	FocusQuery   string        `json:"focus_query,omitempty"`
}

type PromptBound struct {
	List  string `json:"list"`
	Shown int    `json:"shown"`
	Total int    `json:"total"`
	Cut   bool   `json:"cut"`
}

func promptDigest(v View) *PromptDigest {
	var d PromptDigest
	frontierTotal := v.Intents.Pending
	openGoals := v.Goals.Total - v.Goals.Met - v.Goals.Closed
	if openGoals < 0 {
		openGoals = 0
	}
	add := func(list string, shown, total int) {
		if shown == 0 && total == 0 {
			return
		}
		d.Bounded = append(d.Bounded, PromptBound{List: list, Shown: shown, Total: total, Cut: shown < total})
	}
	add("waiting_intents", len(v.Waiting), v.Intents.Waiting)
	add("running_intents", len(v.Running), v.Intents.Running)
	findingsTotal := v.Facts.Total - v.Facts.Notes
	if findingsTotal < 0 {
		findingsTotal = 0
	}
	add("recent_findings", len(v.RecentFindings), findingsTotal)
	add("recent_notes", len(v.RecentNotes), v.Facts.Notes)
	add("done_intents", len(v.Done), v.Intents.Done)
	add("pending_frontier", len(v.Frontier), frontierTotal)
	add("goals.open", len(v.Goals.Open), openGoals)
	add("goals.needs_review", len(v.Goals.NeedsReview), v.Goals.NeedsReviewTotal)
	if v.Coordination != nil {
		add("coordination.entities", len(v.Coordination.Entities), v.Coordination.EntityTotal)
		add("coordination.unreconciled_actions", len(v.Coordination.Unreconciled), v.Coordination.UnreconciledTotal)
	}
	if len(d.Bounded) == 0 {
		return nil
	}
	cut := false
	for _, b := range d.Bounded {
		if b.Cut {
			cut = true
			break
		}
	}
	if cut {
		d.Note = "board 里的每个列表都是有界摘要（最多 20 行）；total 是账本计数，shown 是本轮实际列出的行数，cut=true 表示还有未列出的行。" +
			"完整枚举用下面的 query 分页读取（intents/facts 支持 cursor）；未列出不表示不存在，也不改变任何事实的有效性。" +
			"ports/coverage 是由事实派生的聚合视图，不是按端口/主机的判断；底层事实用 facts_query 枚举。"
		d.IntentsQuery = "$SAKER_BATTLE/intents?limit=200"
		d.FactsQuery = "$SAKER_BATTLE/facts?limit=200"
		d.ChangesQuery = "$SAKER_BATTLE/changes?limit=100"
		d.GraphQuery = "$SAKER_BATTLE/graph?limit=200"
		d.FocusQuery = "$SAKER_BATTLE/focus?intent=in_x（旧事实加 &layer=cold）"
	} else {
		d.Note = "board 里的每个列表都是有界摘要；total 是账本计数，shown 是本轮实际列出的行数；当前没有 cut=true 的列表，未列出不表示不存在，也不改变任何事实的有效性。"
	}
	return &d
}
