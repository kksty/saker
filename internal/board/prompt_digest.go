package board

type PromptDigest struct {
	Note         string        `json:"note"`
	Bounded      []PromptBound `json:"bounded_lists"`
	IntentsQuery string        `json:"intents_query"`
	FactsQuery   string        `json:"facts_query"`
	ChangesQuery string        `json:"changes_query"`
	GraphQuery   string        `json:"graph_query"`
	FocusQuery   string        `json:"focus_query"`
}

type PromptBound struct {
	List  string `json:"list"`
	Shown int    `json:"shown"`
	Total int    `json:"total"`
	Cut   bool   `json:"cut"`
}

func promptDigest(v View) *PromptDigest {
	intentsQuery := "/api/intents?limit=200"
	factsQuery := "/api/facts?limit=200"
	d := &PromptDigest{
		Note: "board 里的每个列表都是有界摘要（最多 20 行）；total 是账本计数，shown 是本轮实际列出的行数，cut=true 表示还有未列出的行。" +
			"完整枚举用下面的 query 分页读取（intents/facts 支持 cursor）；未列出不表示不存在，也不改变任何事实的有效性。" +
			"ports/coverage 是由事实派生的聚合视图，不是按端口/主机的判断；底层事实用 facts_query 枚举。",
		IntentsQuery: intentsQuery,
		FactsQuery:   factsQuery,
		ChangesQuery: "/api/changes?limit=100",
		GraphQuery:   "/api/graph?limit=200",
		FocusQuery:   "/api/focus?intent=in_x（旧事实加 &layer=cold）",
	}
	openTotal := v.Intents.Pending - v.Intents.Stopped
	if openTotal < 0 {
		openTotal = 0
	}
	frontierTotal := v.Intents.Pending
	openGoals := v.Goals.Total - v.Goals.Met - v.Goals.Closed
	if openGoals < 0 {
		openGoals = 0
	}
	add := func(list string, shown, total int) {
		d.Bounded = append(d.Bounded, PromptBound{List: list, Shown: shown, Total: total, Cut: shown < total})
	}
	add("open_intents", len(v.Open), openTotal)
	add("stopped_intents", len(v.Stopped), v.Intents.Stopped)
	add("waiting_intents", len(v.Waiting), v.Intents.Waiting)
	add("running_intents", len(v.Running), v.Intents.Running)
	findingsTotal := v.Facts.Total - v.Facts.Notes
	if findingsTotal < 0 {
		findingsTotal = 0
	}
	add("recent_findings", len(v.RecentFindings), findingsTotal)
	add("recent_notes", len(v.RecentNotes), v.Facts.Notes)
	add("done_intents", len(v.Done), v.Intents.Done)
	add("frontier", len(v.Frontier), frontierTotal)
	add("goals.open", len(v.Goals.Open), openGoals)
	add("goals.needs_review", len(v.Goals.NeedsReview), v.Goals.NeedsReviewTotal)
	if v.Coordination != nil {
		add("coordination.entities", len(v.Coordination.Entities), v.Coordination.EntityTotal)
		add("coordination.unreconciled_actions", len(v.Coordination.Unreconciled), v.Coordination.UnreconciledTotal)
	}
	return d
}
