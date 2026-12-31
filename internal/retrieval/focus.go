package retrieval

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	FocusPageBytes = 32 << 10

	FocusTitleRunes   = 160
	FocusSummaryRunes = 240
)

const (
	FocusHot  = "hot"
	FocusWarm = "warm"
	FocusCold = "cold"
)

const (
	FocusReasonRequired   = "required"
	FocusReasonPinned     = "pinned"
	FocusReasonReference  = "reference"
	FocusReasonProvenance = "provenance"
	FocusReasonSameEntity = "same_recorded_entity"
	FocusReasonSameScope  = "same_recorded_scope"
)

type FocusContract struct {
	Heat   string `json:"heat"`
	Status string `json:"status"`
	Page   string `json:"page"`
}

const (
	FocusHeatNote = "temperature 说明本任务为何引用这一行：required/pinned/reference 为 hot，provenance/same_recorded_entity/same_recorded_scope 为 warm，其余为 cold。" +
		"hot 只表示任务依赖该行，不代表该事实为真或已有证据；是否采信由读者依据账本中的证据与断言版本自行判断。" +
		"claim_form/declared_confidence/severity/tags 同样是记录里的作者声明，不是证据。"
	FocusStatusNote = "withdrawn 表示该事实已被作者或操作员撤回；missing 表示它被任务引用但当前快照里没有这一行；其余行为活跃记录；" +
		"这些与「本页未加载」不是一回事，热度也不改变任何记录。核验记录是另行追加的独立记录，本投影不据此过滤或排序。"
	FocusPageNote = "本页受条数/字节预算限制：has_more 与 next_cursor 是本层继续读取的入口，冷层用 layer=cold；" +
		"未出现在本页不代表该事实不存在、未被任务引用或在账本中消失。"
)

func FocusContractValue() FocusContract {
	return FocusContract{Heat: FocusHeatNote, Status: FocusStatusNote, Page: FocusPageNote}
}

func FocusLayerQuery(intentID, layer string) string {
	if layer == "" || layer == "focus" {
		return "/api/focus?intent=" + intentID
	}
	return "/api/focus?intent=" + intentID + "&layer=" + layer
}

func FocusPremisesQuery(intentID string) string {
	return "/api/graph?root=intent:" + intentID + "&direction=ancestors&depth=0"
}

func FocusReasonCounts(rows []FocusFact) map[string]int {
	out := map[string]int{}
	for _, row := range rows {
		for _, reason := range row.Reasons {
			out[reason]++
		}
	}
	return out
}

type FocusQuery struct {
	Intent string `json:"intent"`
	Layer  string `json:"layer"`
	Cursor string `json:"-"`
	Limit  int    `json:"-"`
}

type FocusFact struct {
	ID                 string              `json:"id"`
	Kind               string              `json:"kind,omitempty"`
	Title              string              `json:"title,omitempty"`
	Summary            string              `json:"summary,omitempty"`
	AppliesTo          *model.FactScope    `json:"applies_to,omitempty"`
	EntityRef          string              `json:"entity_ref,omitempty"`
	Tags               []string            `json:"tags,omitempty"`
	ClaimForm          string              `json:"claim_form,omitempty"`
	DeclaredConfidence string              `json:"declared_confidence,omitempty"`
	ConfidenceState    string              `json:"confidence_state,omitempty"`
	Severity           string              `json:"severity,omitempty"`
	Withdrawn          bool                `json:"withdrawn,omitempty"`
	Missing            bool                `json:"missing,omitempty"`
	Withheld           *model.FactWithheld `json:"withheld,omitempty"`
	Temperature        string              `json:"temperature"`
	Reasons            []string            `json:"reasons"`
	ClaimVersion       uint64              `json:"claim_version,omitempty"`
	RecordVersion      *uint64             `json:"record_version,omitempty"`
	SourceRun          string              `json:"source_run_id,omitempty"`
	ObservedAt         *time.Time          `json:"observed_at,omitempty"`
	EffectiveAt        *time.Time          `json:"effective_at,omitempty"`
	SummaryTruncated   bool                `json:"summary_truncated,omitempty"`
	Query              string              `json:"query"`
}

type FocusPage struct {
	Intent        string         `json:"intent_id"`
	Layer         string         `json:"layer"`
	Facts         []FocusFact    `json:"facts"`
	Hot           int            `json:"hot"`
	Warm          int            `json:"warm"`
	Cold          int            `json:"cold"`
	IndexQuery    string         `json:"index_query"`
	HotQuery      string         `json:"hot_query"`
	WarmQuery     string         `json:"warm_query"`
	ColdQuery     string         `json:"cold_query"`
	FactQuery     string         `json:"fact_query"`
	Premises      string         `json:"premises"`
	PremisesQuery string         `json:"premises_query"`
	Experience    string         `json:"experience_query"`
	ReasonCounts  map[string]int `json:"reason_counts"`
	Contract      FocusContract  `json:"contract"`
	PageInfo
}

const focusLayerAll = "all"

func FocusItems(db store.DB, intentID string, versions map[string]uint64) ([]FocusFact, error) {
	plan, err := newFocusPlan(db, intentID, focusLayerAll, versions)
	if err != nil {
		return nil, err
	}
	out := make([]FocusFact, 0, len(plan.order))
	for _, item := range plan.order {
		out = append(out, plan.materialize(item))
	}
	return out, nil
}

type focusOrder struct {
	id          string
	temperature string
	fact        int
	missing     *FocusFact
}

type focusPlan struct {
	db              store.DB
	versions        map[string]uint64
	reasons         map[string][]string
	hot, warm, cold int
	reasonCounts    map[string]int
	order           []focusOrder
}

func newFocusPlan(db store.DB, intentID, layer string, versions map[string]uint64) (*focusPlan, error) {
	reasons, err := focusReasons(db, intentID)
	if err != nil {
		return nil, err
	}
	p := &focusPlan{db: db, versions: versions, reasons: reasons, reasonCounts: map[string]int{}}
	orderCap := 64
	if layer == FocusCold || layer == focusLayerAll {
		orderCap = len(db.Facts)
	}
	p.order = make([]focusOrder, 0, orderCap)
	for _, why := range reasons {
		for _, reason := range why {
			p.reasonCounts[reason]++
		}
	}
	pending := make(map[string]struct{}, len(reasons))
	for id := range reasons {
		pending[id] = struct{}{}
	}
	for i := range db.Facts {
		f := db.Facts[i]
		delete(pending, f.ID)
		temp := focusTemperature(reasons[f.ID])
		p.count(temp)
		if focusLayerMatches(layer, temp) {
			p.order = append(p.order, focusOrder{id: f.ID, temperature: temp, fact: i})
		}
	}
	for id := range pending {
		why := reasons[id]
		temp := focusTemperature(why)
		p.count(temp)
		if !focusLayerMatches(layer, temp) {
			continue
		}
		row := FocusFact{
			ID:          id,
			Missing:     true,
			Temperature: temp,
			Reasons:     append([]string{}, why...),
			Query:       "/api/facts/" + id,
		}
		p.order = append(p.order, focusOrder{id: id, temperature: temp, fact: -1, missing: &row})
	}
	rank := focusRank()
	sort.Slice(p.order, func(i, j int) bool {
		a, b := p.order[i], p.order[j]
		if rank[a.temperature] != rank[b.temperature] {
			return rank[a.temperature] < rank[b.temperature]
		}
		return a.id < b.id
	})
	return p, nil
}

func (p *focusPlan) count(temperature string) {
	switch temperature {
	case FocusHot:
		p.hot++
	case FocusWarm:
		p.warm++
	default:
		p.cold++
	}
}

func (p *focusPlan) materialize(item focusOrder) FocusFact {
	if item.missing != nil {
		return *item.missing
	}
	return focusRow(p.db.Facts[item.fact], p.reasons, p.versions)
}

func focusReasons(db store.DB, intentID string) (map[string][]string, error) {
	var task *model.Intent
	for i := range db.Intents {
		if db.Intents[i].ID == intentID {
			task = &db.Intents[i]
			break
		}
	}
	if task == nil {
		return nil, fmt.Errorf("意图不存在：%s", intentID)
	}
	reasons := map[string][]string{}
	addReason := func(id, reason string) {
		if id == "" || slices.Contains(reasons[id], reason) {
			return
		}
		reasons[id] = append(reasons[id], reason)
	}
	for _, id := range task.FromFactIDs {
		addReason(id, FocusReasonRequired)
	}
	for _, id := range task.PinnedFactIDs {
		addReason(id, FocusReasonPinned)
	}
	for _, id := range task.ContextFactIDs {
		addReason(id, FocusReasonReference)
	}
	for _, id := range TaskSources(db, intentID) {
		addReason(id, FocusReasonProvenance)
	}
	entities := map[string]bool{}
	scopes := map[string]bool{}
	for _, ref := range task.InterestEntityRefs {
		if ref != "" {
			entities[ref] = true
		}
	}
	hotIDs := append(append(append([]string(nil), task.FromFactIDs...), task.PinnedFactIDs...), task.ContextFactIDs...)
	wanted := make(map[string]bool, len(hotIDs))
	for _, id := range hotIDs {
		wanted[id] = true
	}
	for _, f := range db.Facts {
		if !wanted[f.ID] {
			continue
		}
		if f.EntityRef != "" {
			entities[f.EntityRef] = true
		}
		if scope := factScopeKey(f); scope != "" {
			scopes[scope] = true
		}
	}
	for _, f := range db.Facts {
		if f.EntityRef != "" && entities[f.EntityRef] {
			addReason(f.ID, FocusReasonSameEntity)
		}
		if scope := factScopeKey(f); scope != "" && scopes[scope] {
			addReason(f.ID, FocusReasonSameScope)
		}
	}
	return reasons, nil
}

func factScopeKey(f model.Fact) string {
	if f.AppliesTo == nil {
		return ""
	}
	return f.EntityRef + "\x00" + f.AppliesTo.Label()
}

func focusRow(f model.Fact, reasons map[string][]string, versions map[string]uint64) FocusFact {
	row := FocusFact{
		ID:                 f.ID,
		Kind:               f.Kind,
		Title:              clip(f.Title, FocusTitleRunes),
		Summary:            clip(f.Summary, FocusSummaryRunes),
		SummaryTruncated:   len([]rune(f.Summary)) > FocusSummaryRunes,
		AppliesTo:          f.AppliesTo,
		EntityRef:          f.EntityRef,
		Tags:               f.Tags,
		ClaimForm:          f.ClaimForm,
		DeclaredConfidence: f.DeclaredConfidence,
		ConfidenceState:    f.ConfidenceState(),
		Severity:           f.Severity,
		Withdrawn:          f.Withdrawn(),
		Reasons:            reasons[f.ID],
		SourceRun:          f.SourceRunID,
		Query:              "/api/facts/" + f.ID,
	}
	if row.Reasons == nil {
		row.Reasons = []string{}
	}
	if f.ClaimVersion > 0 {
		row.ClaimVersion = f.ClaimVersion
	}
	if version, ok := versions[f.ID]; ok {
		v := version
		row.RecordVersion = &v
	}
	if f.ObservedAt != nil {
		at := *f.ObservedAt
		row.ObservedAt = &at
	}
	if f.EffectiveAt != nil {
		at := *f.EffectiveAt
		row.EffectiveAt = &at
	}
	row.Temperature = focusTemperature(row.Reasons)
	return row
}

const (
	FocusWithheldNoteMissing          = "本次读取未展示正文：该记录当前不可见，已不在账本中"
	FocusWithheldNoteWithdrawn        = "本次读取未展示正文：该记录已撤回"
	FocusWithheldNoteAssertionChanged = "本次读取未展示正文：该记录已有更新断言，请按 id 重读当前版本"
)

func WithholdFocusFact(row *FocusFact, reason, note string) {
	row.Withheld = &model.FactWithheld{Reason: reason, Note: note}
	row.Withdrawn = reason == model.WithheldWithdrawn
	row.Missing = reason == model.WithheldMissing
	row.Title = ""
	row.Summary = ""
	row.ClaimVersion = 0
	row.RecordVersion = nil
	row.ObservedAt = nil
	row.EffectiveAt = nil
	row.AppliesTo = nil
	row.EntityRef = ""
	row.Tags = nil
	row.ClaimForm = ""
	row.DeclaredConfidence = ""
	row.ConfidenceState = ""
	row.Severity = ""
	row.SourceRun = ""
	row.SummaryTruncated = false
}

func focusTemperature(reasons []string) string {
	warm := false
	for _, reason := range reasons {
		switch reason {
		case FocusReasonRequired, FocusReasonPinned, FocusReasonReference:
			return FocusHot
		case FocusReasonProvenance, FocusReasonSameEntity, FocusReasonSameScope:
			warm = true
		}
	}
	if warm {
		return FocusWarm
	}
	return FocusCold
}

func focusRank() map[string]int {
	return map[string]int{FocusHot: 0, FocusWarm: 1, FocusCold: 2}
}

func Focus(s *store.Store, q FocusQuery) (FocusPage, error) {
	layer, err := focusLayer(q.Layer)
	if err != nil {
		return FocusPage{}, err
	}
	key := queryKey(struct {
		Type  string
		Query FocusQuery
	}{"focus", q})
	db, c, err := read(s, q.Cursor, key)
	if err != nil {
		return FocusPage{}, err
	}
	versions, err := s.FactVersionsAt(c.Version)
	if err != nil {
		return FocusPage{}, err
	}
	plan, err := newFocusPlan(db, q.Intent, layer, versions)
	if err != nil {
		return FocusPage{}, err
	}
	out := FocusPage{
		Intent:        q.Intent,
		Layer:         layer,
		Facts:         []FocusFact{},
		Hot:           plan.hot,
		Warm:          plan.warm,
		Cold:          plan.cold,
		IndexQuery:    FocusLayerQuery(q.Intent, "focus"),
		HotQuery:      FocusLayerQuery(q.Intent, FocusHot),
		WarmQuery:     FocusLayerQuery(q.Intent, FocusWarm),
		ColdQuery:     FocusLayerQuery(q.Intent, FocusCold),
		FactQuery:     "/api/facts?intent=" + q.Intent,
		Premises:      ".saker/context.json",
		PremisesQuery: FocusPremisesQuery(q.Intent),
		Experience:    "/api/experience?intent=" + q.Intent + "&projection=index",
		ReasonCounts:  plan.reasonCounts,
		Contract:      FocusContractValue(),
	}
	rows := plan.order
	out.Total = len(rows)
	out.Version = c.Version
	if c.Offset > len(rows) {
		return out, fmt.Errorf("invalid_cursor: offset outside snapshot")
	}
	used := 0
	for c.Offset < len(rows) && len(out.Facts) < pageLimit(q.Limit) {
		row := plan.materialize(rows[c.Offset])
		raw, err := json.Marshal(row)
		if err != nil {
			return out, err
		}
		if len(out.Facts) > 0 && used+len(raw) > FocusPageBytes {
			break
		}
		used += len(raw)
		out.Facts = append(out.Facts, row)
		c.Offset++
	}
	out.HasMore = c.Offset < len(rows)
	if out.HasMore {
		out.NextCursor = encode(c)
	}
	return out, nil
}

func focusLayer(raw string) (string, error) {
	switch raw {
	case "", "focus":
		return "focus", nil
	case FocusHot, FocusWarm, FocusCold:
		return raw, nil
	default:
		return "", fmt.Errorf("invalid_layer: 图层只能是 focus/hot/warm/cold")
	}
}

func focusLayerMatches(layer, temperature string) bool {
	if layer == focusLayerAll {
		return true
	}
	if layer == "focus" {
		return temperature != FocusCold
	}
	return layer == temperature
}
