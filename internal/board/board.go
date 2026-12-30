package board

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type View struct {
	ContentHash        string              `json:"-"`
	Supervision        []RunPulse          `json:"-"`
	GeneratedAt        time.Time           `json:"generated_at"`
	Revision           uint64              `json:"-"`
	Intents            Counts              `json:"intents"`
	Facts              FactStats           `json:"facts"`
	Evidence           int                 `json:"evidence"`
	Runs               RunCounts           `json:"runs"`
	Goals              GoalStats           `json:"goals"`
	Open               []Item              `json:"open_intents"`
	Stopped            []Item              `json:"stopped_intents,omitempty"`
	Waiting            []Item              `json:"waiting_intents,omitempty"`
	Running            []Item              `json:"running_intents"`
	RunAttention       []RunAttention      `json:"run_attention,omitempty"`
	UnchangedRecent    int                 `json:"unchanged_recent,omitempty"`
	PromptDelta        *PromptDelta        `json:"prompt_delta,omitempty"`
	RecentFindings     []Item              `json:"recent_findings"`
	RecentNotes        []Item              `json:"recent_notes"`
	Done               []string            `json:"done_intents"`
	Frontier           []FrontierItem      `json:"frontier,omitempty"`
	Ports              []PortGroup         `json:"ports,omitempty"`
	Coverage           []CoverageItem      `json:"coverage,omitempty"`
	CoverageSummary    *CoverageSummary    `json:"coverage_summary,omitempty"`
	CoverageBlindSpots []CoverageBlindSpot `json:"coverage_blind_spots,omitempty"`
	Coordination       *Coordination       `json:"coordination,omitempty"`
	Playbooks          PlaybookStats       `json:"playbooks"`
	Redispatch         RedispatchStats     `json:"redispatch"`
	Progress           *ProgressStats      `json:"progress,omitempty"`
	IngestPending      []IngestPendingItem `json:"ingest_pending,omitempty"`
	PromptDigest       *PromptDigest       `json:"prompt_digest,omitempty"`
	Capacity           *Capacity           `json:"capacity,omitempty"`
}

type Capacity struct {
	Limit           int  `json:"limit"`
	Running         int  `json:"running"`
	Free            *int `json:"free,omitempty"`
	InstanceLimit   *int `json:"instance_limit,omitempty"`
	InstanceRunning *int `json:"instance_running,omitempty"`
	InstanceFree    *int `json:"instance_free,omitempty"`
}

func CapacityOf(running, limit int) *Capacity {
	c := &Capacity{Limit: limit, Running: running}
	if limit > 0 {
		free := limit - running
		if free < 0 {
			free = 0
		}
		c.Free = &free
	}
	return c
}

func CapacityWithInstance(running, limit, instanceRunning, instanceLimit int) *Capacity {
	c := CapacityOf(running, limit)
	ir, il := instanceRunning, instanceLimit
	c.InstanceRunning, c.InstanceLimit = &ir, &il
	if instanceLimit > 0 {
		free := instanceLimit - instanceRunning
		if free < 0 {
			free = 0
		}
		c.InstanceFree = &free
	}
	return c
}

type IngestPendingItem struct {
	Run       string                     `json:"run"`
	IntentID  string                     `json:"intent_id,omitempty"`
	At        time.Time                  `json:"at"`
	Status    string                     `json:"status"`
	Persisted int                        `json:"persisted"`
	Declared  int                        `json:"declared"`
	Pending   []model.PendingDeclaration `json:"pending,omitempty"`
	Reasons   []string                   `json:"reasons,omitempty"`
}

type RedispatchStats struct {
	Total      int `json:"total"`
	Directions int `json:"directions"`
}

type ProgressStats struct {
	Activity   int        `json:"activity"`
	Knowledge  int        `json:"knowledge"`
	Acceptance int        `json:"acceptance"`
	At         *time.Time `json:"at,omitempty"`
}

type PlaybookStats struct {
	NeedsReconfirmation int `json:"needs_reconfirmation,omitempty"`
	Archived            int `json:"archived,omitempty"`
	Total               int `json:"total"`
	Confirmed           int `json:"confirmed"`
	Candidates          int `json:"candidates"`
	Retired             int `json:"retired,omitempty"`
}

type FrontierItem struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Summary           string   `json:"summary,omitempty"`
	ParentIntentID    string   `json:"parent_intent_id,omitempty"`
	CreatedBy         string   `json:"created_by_participant_id,omitempty"`
	Status            string   `json:"status,omitempty"`
	Ready             bool     `json:"ready"`
	Blocked           []string `json:"blocked_on,omitempty"`
	Prerequisites     int      `json:"prerequisites"`
	NoPremise         bool     `json:"no_premise,omitempty"`
	PremiseChanged    []string `json:"premise_changed,omitempty"`
	PremiseOutOfScope []string `json:"premise_out_of_scope,omitempty"`
	LastStop          string   `json:"last_stop,omitempty"`
	Declared          int      `json:"last_declared,omitempty"`
	EvalPass          *bool    `json:"eval_pass,omitempty"`
	EvalReason        string   `json:"eval_reason,omitempty"`
	EvalRounds        int      `json:"eval_rounds,omitempty"`
}

type PortGroup struct {
	Port    string   `json:"port"`
	Hosts   []string `json:"hosts"`
	Members []string `json:"members"`
}

type CoverageItem struct {
	Host               string     `json:"host"`
	Services           int        `json:"services,omitempty"`
	LastObservedAt     *time.Time `json:"last_observed_at,omitempty"`
	LastEnteredAt      *time.Time `json:"last_entered_at,omitempty"`
	ObservationUnknown int        `json:"observation_unknown,omitempty"`
	LastIntent         string     `json:"last_intent,omitempty"`
	Open               bool       `json:"open,omitempty"`
	Running            bool       `json:"running,omitempty"`
}

const CoverageBlindSpotLimit = 10

type CoverageSummary struct {
	Tested   int `json:"tested"`
	Untested int `json:"untested"`
	Hosts    int `json:"hosts"`
}

type CoverageBlindSpot struct {
	Host         string `json:"host"`
	SelectorKind string `json:"selector_kind"`
	Selector     string `json:"selector"`
	Condition    string `json:"condition,omitempty"`
	Fact         string `json:"fact,omitempty"`
}

type Counts struct {
	Total   int `json:"total"`
	Pending int `json:"pending"`
	Stopped int `json:"stopped,omitempty"`
	Running int `json:"running"`
	Waiting int `json:"waiting,omitempty"`
	Done    int `json:"done"`
	Parked  int `json:"parked"`
}

type FactStats struct {
	Total        int            `json:"total"`
	WithEvidence int            `json:"with_evidence"`
	WithRefs     int            `json:"with_refs,omitempty"`
	WithRefsOnly int            `json:"with_refs_only,omitempty"`
	Withdrawn    int            `json:"withdrawn,omitempty"`
	Notes        int            `json:"notes"`
	ByKind       map[string]int `json:"by_kind"`
	ByOrigin     map[string]int `json:"by_origin"`
}

type RunCounts struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Done     int `json:"done"`
	Failed   int `json:"failed"`
	Canceled int `json:"canceled"`
}

type GoalStats struct {
	NeedsReview      []GoalItem `json:"needs_review,omitempty"`
	NeedsReviewTotal int        `json:"needs_review_total,omitempty"`
	Total            int        `json:"total"`
	Closed           int        `json:"closed,omitempty"`
	Met              int        `json:"met"`
	Open             []GoalItem `json:"open"`
	CurrentGoalID    string     `json:"current_goal_id,omitempty"`
}

type GoalItem struct {
	ChangedFacts []string `json:"changed_facts,omitempty"`
	ID           string   `json:"id"`
	Statement    string   `json:"statement"`
	Start        string   `json:"start,omitempty"`
	Quantified   string   `json:"quantified_target,omitempty"`
}

type Item struct {
	ClaimVersion     uint64           `json:"-"`
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	ParentIntentID   string           `json:"parent_intent_id,omitempty"`
	CreatedBy        string           `json:"created_by_participant_id,omitempty"`
	Summary          string           `json:"summary,omitempty"`
	SummaryTruncated bool             `json:"summary_truncated,omitempty"`
	LatestFactID     string           `json:"latest_fact_id,omitempty"`
	Status           string           `json:"status,omitempty"`
	Withdrawn        bool             `json:"withdrawn,omitempty"`
	Kind             string           `json:"kind,omitempty"`
	Origin           string           `json:"origin,omitempty"`
	SourceRef        string           `json:"source_ref,omitempty"`
	Evidence         int              `json:"evidence,omitempty"`
	AppliesTo        *model.FactScope `json:"applies_to,omitempty"`
	Tags             []string         `json:"tags,omitempty"`
	ClaimForm        string           `json:"claim_form,omitempty"`
	Refs             int              `json:"refs,omitempty"`
	Attempts         int              `json:"attempts,omitempty"`
	IntentID         string           `json:"intent_id,omitempty"`
	DispatchedBy     string           `json:"dispatched_by,omitempty"`
	CreatedAt        time.Time        `json:"created_at"`
	Profile          string           `json:"profile,omitempty"`
	Tier             string           `json:"tier,omitempty"`
	Pulse            *RunPulse        `json:"pulse,omitempty"`
}

type RunPulse struct {
	Run                string     `json:"run"`
	StartedAt          time.Time  `json:"started_at"`
	LastEventAt        *time.Time `json:"last_event_at,omitempty"`
	IdleSeconds        int        `json:"idle_seconds"`
	Events             int        `json:"events"`
	DeclaredFacts      int        `json:"declared_facts,omitempty"`
	ToolFailures       int        `json:"tool_failures,omitempty"`
	ContextTokens      int        `json:"context_tokens,omitempty"`
	ContextWindow      int        `json:"context_window,omitempty"`
	State              string     `json:"state,omitempty"`
	Compactions        int        `json:"compactions,omitempty"`
	LastCompactionAt   *time.Time `json:"last_compaction_at,omitempty"`
	LastAcceptanceAt   *time.Time `json:"last_acceptance_at,omitempty"`
	DryEvalRounds      int        `json:"dry_eval_rounds,omitempty"`
	HandoffRecommended bool       `json:"handoff_recommended,omitempty"`
	LastKind           string     `json:"last_kind,omitempty"`
	LastTool           string     `json:"last_tool,omitempty"`
	LastText           string     `json:"last_text,omitempty"`
	OpenTools          int        `json:"open_tools,omitempty"`
	SessionActivity    string     `json:"session_activity,omitempty"`
}

type RunAttention struct {
	Run      string   `json:"run"`
	IntentID string   `json:"intent_id,omitempty"`
	Reasons  []string `json:"reasons,omitempty"`
	Detail   string   `json:"detail"`
}

const AcceptanceStaleReason = "acceptance_stale"

func runAttentionOf(in model.Intent, p RunPulse, now time.Time) *RunAttention {
	var reasons, parts []string
	if p.Compactions >= model.HandoffCompactions {
		reasons = append(reasons, model.HandoffReasonCompactions)
		parts = append(parts, fmt.Sprintf("本会话已压缩 %d 次（记忆有损）", p.Compactions))
	}
	if p.DryEvalRounds >= model.HandoffDryEvalRounds {
		reasons = append(reasons, model.HandoffReasonDryEvalRounds)
		parts = append(parts, fmt.Sprintf("连续 %d 轮验收未通过", p.DryEvalRounds))
	}
	since := p.StartedAt
	if p.LastAcceptanceAt != nil {
		since = *p.LastAcceptanceAt
	}
	if !since.IsZero() && now.Sub(since) >= model.AcceptanceStaleAfter {
		reasons = append(reasons, AcceptanceStaleReason)
		parts = append(parts, fmt.Sprintf("已 %d 分钟没有验收评估结论", int(now.Sub(since)/time.Minute)))
	}
	if len(reasons) == 0 {
		return nil
	}
	return &RunAttention{
		Run:      p.Run,
		IntentID: in.ID,
		Reasons:  reasons,
		Detail:   strings.Join(parts, "；") + "。可考虑换执行者接手或收口；不自动停止。",
	}
}

func settledRunAttention(in model.Intent, r model.Run) RunAttention {
	reasons := append([]string(nil), r.HandoffReasons...)
	var parts []string
	if r.Compactions >= model.HandoffCompactions {
		parts = append(parts, fmt.Sprintf("该会话已压缩 %d 次（记忆有损）", r.Compactions))
	}
	if r.DryEvalRounds >= model.HandoffDryEvalRounds {
		parts = append(parts, fmt.Sprintf("连续 %d 轮验收未通过", r.DryEvalRounds))
	}
	detail := "上一轮 run " + r.ID + " 已记录交接建议"
	if len(parts) > 0 {
		detail += "（" + strings.Join(parts, "；") + "）"
	}
	return RunAttention{
		Run:      r.ID,
		IntentID: in.ID,
		Reasons:  reasons,
		Detail:   detail + "。可考虑换执行者接手或收口；不自动停止。",
	}
}

func pulseOf(r model.Run) *RunPulse {
	last := r.StartedAt
	if r.LastEventAt != nil {
		last = *r.LastEventAt
	}
	idle := int(time.Since(last).Seconds())
	if idle < 0 {
		idle = 0
	}
	return &RunPulse{
		Run:                r.ID,
		StartedAt:          r.StartedAt,
		LastEventAt:        r.LastEventAt,
		IdleSeconds:        idle,
		Events:             r.Events,
		DeclaredFacts:      r.DeclaredFacts,
		ToolFailures:       r.ToolFailures,
		ContextTokens:      r.ContextTokens,
		ContextWindow:      r.ContextWindow,
		State:              r.LastState,
		Compactions:        r.Compactions,
		LastCompactionAt:   r.LastCompactionAt,
		LastAcceptanceAt:   r.LastAcceptanceAt,
		DryEvalRounds:      r.DryEvalRounds,
		HandoffRecommended: r.HandoffRecommended,
		LastKind:           r.LastEventKind,
		LastTool:           r.LastEventTool,
		LastText:           r.LastEventText,
		OpenTools:          len(r.OpenToolCalls),
		SessionActivity:    r.SessionActivity,
	}
}

func (v View) HasIdleRun(d time.Duration) bool {
	for _, it := range v.Running {
		if it.Pulse != nil && time.Duration(it.Pulse.IdleSeconds)*time.Second >= d {
			return true
		}
	}
	return false
}

const PromptSummaryRunes = 240

func ForPrompt(v View) View {
	out := ForSession(v)
	out.Open = nil
	out.Stopped = nil
	out.Waiting = promptItems(out.Waiting)
	out.Frontier = promptFrontier(v.Frontier)
	if v.CoverageSummary != nil {
		summary := *v.CoverageSummary
		out.CoverageSummary = &summary
	}
	out.CoverageBlindSpots = promptBlindSpots(v.CoverageBlindSpots)
	out.PromptDigest = promptDigest(out)
	return out
}

func promptBlindSpots(spots []CoverageBlindSpot) []CoverageBlindSpot {
	if len(spots) == 0 {
		return nil
	}
	if len(spots) > CoverageBlindSpotLimit {
		spots = spots[:CoverageBlindSpotLimit]
	}
	return append([]CoverageBlindSpot(nil), spots...)
}

func ForSession(v View) View {
	v.Facts.WithRefsOnly = 0
	v.RecentFindings = decisionFacts(v.RecentFindings)
	v.RecentNotes = decisionFacts(v.RecentNotes)
	if len(v.Running) > 0 {
		running := make([]Item, len(v.Running))
		copy(running, v.Running)
		for i := range running {
			running[i].Summary = ""
			running[i].SummaryTruncated = false
		}
		v.Running = running
	}
	v.Coverage, v.Ports = nil, nil
	for i := range v.IngestPending {
		pending := append([]model.PendingDeclaration(nil), v.IngestPending[i].Pending...)
		for j := range pending {
			pending[j].Title = ""
			pending[j].Reasons = append([]string(nil), pending[j].Reasons...)
		}
		v.IngestPending[i].Pending = pending
	}
	return v
}

func decisionFacts(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		if it.Kind != "note" {
			clipItemSummary(&it)
			it.Tags = append([]string(nil), it.Tags...)
		} else {
			it.Summary = "线索：正文不进入决策上下文"
			it.SummaryTruncated = false
			it.Tags = resultTags(it.Tags)
		}
		out[i] = it
	}
	return out
}

func resultTags(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if strings.HasPrefix(tag, model.ResultPrefix) {
			out = append(out, tag)
		}
	}
	return out
}

func promptFrontier(items []FrontierItem) []FrontierItem {
	if len(items) == 0 {
		return items
	}
	out := make([]FrontierItem, len(items))
	for i, it := range items {
		it.Summary = promptClip(it.Summary, PromptSummaryRunes)
		it.EvalReason = promptClip(it.EvalReason, PromptSummaryRunes)
		out[i] = it
	}
	return out
}

func promptItems(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		clipItemSummary(&it)
		out[i] = it
	}
	return out
}

func clipItemSummary(it *Item) {
	truncated := len([]rune(it.Summary)) > PromptSummaryRunes
	it.Summary = promptClip(it.Summary, PromptSummaryRunes)
	it.SummaryTruncated = truncated
}

func promptClip(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func Build(s *store.Store, limit int) View {
	return BuildFromDB(s.Snapshot(), limit)
}

func BuildFromDB(db store.DB, limit int) View {
	if limit <= 0 {
		limit = 20
	}
	if db.ContentHash == "" && db.Memory != nil {
		db.ContentHash = db.Memory.ContentHash
	}
	factsByID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		factsByID[f.ID] = f
	}
	runsByID := make(map[string]model.Run, len(db.Runs))
	for _, r := range db.Runs {
		runsByID[r.ID] = r
	}
	generations := model.DispatchGenerations(db.Intents, db.Runs)
	latestFact := make(map[string]string, len(db.Facts))
	for _, f := range db.Facts {
		if f.Withdrawn() {
			continue
		}
		latestFact[f.IntentID] = f.ID
	}
	now := time.Now()
	v := View{
		ContentHash:    db.ContentHash,
		GeneratedAt:    now,
		Revision:       db.ReadRevision,
		Facts:          FactStats{ByKind: map[string]int{}, ByOrigin: map[string]int{}},
		Goals:          GoalStats{Open: []GoalItem{}},
		Open:           []Item{},
		Stopped:        []Item{},
		Waiting:        []Item{},
		Running:        []Item{},
		RecentFindings: []Item{},
		RecentNotes:    []Item{},
		Done:           []string{},
		Frontier:       []FrontierItem{},
		Ports:          []PortGroup{},
		Coverage:       []CoverageItem{},
	}
	if mem := db.Memory; mem != nil && mem.LastRoundAt != nil {
		at := *mem.LastRoundAt
		v.Progress = &ProgressStats{
			Activity:   mem.LastRoundActivity,
			Knowledge:  mem.LastRoundKnowledge,
			Acceptance: mem.LastRoundAcceptance,
			At:         &at,
		}
	}
	settlementRuns := append([]model.Run(nil), db.Runs...)
	sort.SliceStable(settlementRuns, func(i, j int) bool { return settlementRuns[i].StartedAt.After(settlementRuns[j].StartedAt) })
	for _, r := range settlementRuns {
		if r.Purpose != "" || r.Ingest == nil || r.Ingest.Committed {
			continue
		}
		if len(v.IngestPending) >= 5 {
			break
		}
		v.IngestPending = append(v.IngestPending, IngestPendingItem{
			Run:       r.ID,
			IntentID:  r.IntentID,
			At:        r.StartedAt,
			Status:    r.Ingest.Status,
			Persisted: r.Ingest.PersistedFacts + r.Ingest.PersistedPlaybooks,
			Declared:  r.Ingest.Declared,
			Pending:   append([]model.PendingDeclaration(nil), r.Ingest.Pending...),
			Reasons:   append([]string(nil), r.Ingest.Reasons...),
		})
	}

	cov := coverage.Build(db)
	countedObservations := coverageCountedObservations(cov, factsByID)

	for _, in := range db.Intents {
		v.Intents.Total++
		generation := generations[in.ID]
		if generation > 1 {
			v.Redispatch.Total += generation - 1
			v.Redispatch.Directions++
		}
		switch in.Status {
		case model.StatusPending:
			v.Intents.Pending++
			if in.StoppedBy != "" || in.StoppedReason != "" {
				v.Intents.Stopped++
			}
		case model.StatusRunning:
			v.Intents.Running++
		case model.StatusWaiting:
			v.Intents.Waiting++
		case model.StatusDone:
			v.Intents.Done++
		case model.StatusParked:
			v.Intents.Parked++
		}
	}

	limitDone := limit / 2
	if limitDone < 5 {
		limitDone = 5
	}
	for i := len(db.Intents) - 1; i >= 0 && (len(v.Open) < limit || len(v.Stopped) < limit || len(v.Waiting) < limit || len(v.Running) < limit || len(v.Done) < limitDone); i-- {
		in := db.Intents[i]
		it := Item{
			ID:             in.ID,
			Title:          in.Title,
			ParentIntentID: in.ParentIntentID,
			CreatedBy:      in.CreatedBy,
			Summary:        in.Description,
			Status:         in.Status,
			Attempts:       generations[in.ID],
			IntentID:       in.ID,
			CreatedAt:      in.CreatedAt,
		}
		if in.Wait != nil && in.Wait.Operator != nil {
			it.Summary = "等待操作员：" + in.Wait.Operator.Request
			if in.Wait.Operator.CompletedAt != nil {
				it.Summary = "操作员已完成，等待继续；尚未验证现场"
				if in.Wait.Operator.Resolution == model.OperatorUnavailable {
					it.Summary = "人工操作无法完成，等待继续评估；登录前提未满足"
				}
			}
		}
		if in.Status == model.StatusRunning {
			it.Summary = ""
			it.LatestFactID = latestFact[in.ID]
			if r, ok := runsByID[in.RunID]; ok {
				it.Pulse = pulseOf(r)
				it.DispatchedBy = r.DispatchedBy
				v.Supervision = append(v.Supervision, *it.Pulse)
				it.Profile = r.ResolvedProfile
				it.Tier = r.Tier
			}
		}
		if it.Profile == "" {
			it.Profile = in.Profile
		}
		switch in.Status {
		case model.StatusPending:
			if in.StoppedBy != "" || in.StoppedReason != "" {
				if len(v.Stopped) < limit {
					v.Stopped = append(v.Stopped, it)
				}
			} else if len(v.Open) < limit {
				v.Open = append(v.Open, it)
			}
		case model.StatusRunning:
			if len(v.Running) < limit {
				v.Running = append(v.Running, it)
			}
		case model.StatusWaiting:
			if len(v.Waiting) < limit {
				v.Waiting = append(v.Waiting, it)
			}
		case model.StatusDone:
			if len(v.Done) < limitDone {
				v.Done = append(v.Done, in.Title)
			}
		}
	}

	for i := len(db.Intents) - 1; i >= 0 && len(v.Frontier) < limit; i-- {
		in := db.Intents[i]
		if in.Status != model.StatusPending {
			continue
		}
		fi := FrontierItem{
			ID: in.ID, Title: in.Title, Summary: in.Description, ParentIntentID: in.ParentIntentID, Status: in.Status,
			CreatedBy:      in.CreatedBy,
			Ready:          in.StoppedBy == "" && in.StoppedReason == "",
			Prerequisites:  len(in.FromFactIDs),
			NoPremise:      len(in.FromFactIDs) == 0,
			PremiseChanged: store.PremiseClaimsChanged(in, factsByID),
		}
		target := TargetEntityRefs(in, factsByID)
		for _, id := range in.FromFactIDs {
			f, ok := factsByID[id]
			switch {
			case !ok:
				fi.Blocked = append(fi.Blocked, id+"（不存在）")
			case f.Withdrawn():
				fi.Blocked = append(fi.Blocked, id+"（已撤回）")
			case FactEntityScope(f, target) == EntityScopeOther:
				fi.PremiseOutOfScope = append(fi.PremiseOutOfScope, id)
			}
		}
		if r, ok := runsByID[in.RunID]; ok {
			fi.LastStop = r.StopReason
			fi.Declared = r.DeclaredFacts
			if r.EvalPass != nil {
				pass := *r.EvalPass
				fi.EvalPass = &pass
				fi.EvalReason = r.EvalReason
				fi.EvalRounds = r.EvalRounds
			}
		}
		v.Frontier = append(v.Frontier, fi)
	}

	type ranked struct {
		it   Item
		rank int
	}
	all := make([]ranked, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.Withdrawn() {
			v.Facts.Withdrawn++
			continue
		}
		v.Facts.Total++
		if f.Kind == "note" {
			v.Facts.Notes++
		}
		v.Facts.ByKind[f.Kind]++
		v.Facts.ByOrigin[originOf(f.Origin)]++
		if len(f.EvidenceIDs) > 0 {
			v.Facts.WithEvidence++
		}
		if len(f.Refs) > 0 {
			v.Facts.WithRefs++
			if len(f.EvidenceIDs) == 0 {
				v.Facts.WithRefsOnly++
			}
		}
		all = append(all, ranked{
			rank: originRank(f.Origin),
			it: Item{
				ID:           f.ID,
				ClaimVersion: f.ClaimVersion,
				Title:        f.Title,
				Summary:      f.Summary,
				Kind:         f.Kind,
				Origin:       originOf(f.Origin),
				SourceRef:    f.SourceRef,
				AppliesTo:    f.AppliesTo,
				Tags:         append([]string(nil), f.Tags...),
				ClaimForm:    f.ClaimForm,
				Evidence:     len(f.EvidenceIDs),
				Refs:         len(f.Refs),
				IntentID:     f.IntentID,
				CreatedAt:    f.CreatedAt,
			},
		})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank < all[j].rank
		}
		return all[i].it.CreatedAt.After(all[j].it.CreatedAt)
	})
	for i := 0; i < len(all); i++ {
		it := all[i].it
		if it.Kind == "note" {
			if len(v.RecentNotes) >= limit {
				continue
			}
			v.RecentNotes = append(v.RecentNotes, it)
			continue
		}
		if len(v.RecentFindings) >= limit {
			continue
		}
		v.RecentFindings = append(v.RecentFindings, it)
	}

	v.Evidence = len(db.Evidence)

	for _, g := range db.Goals {
		v.Goals.Total++
		if g.Closed {
			v.Goals.Closed++
			continue
		}
		if g.Met {
			v.Goals.Met++
			if g.ReceiptStale {
				v.Goals.NeedsReviewTotal++
				if len(v.Goals.NeedsReview) < limit {
					v.Goals.NeedsReview = append(v.Goals.NeedsReview, GoalItem{ID: g.ID, Statement: g.Statement, Start: g.Start, Quantified: g.QuantifiedTarget, ChangedFacts: append([]string(nil), g.ReceiptChanged...)})
				}
			}
			continue
		}
		if len(v.Goals.Open) < limit {
			v.Goals.Open = append(v.Goals.Open, GoalItem{
				ID:         g.ID,
				Statement:  g.Statement,
				Start:      g.Start,
				Quantified: g.QuantifiedTarget,
			})
		}
	}
	if current := store.CurrentOpenGoal(db.Goals); current != nil {
		v.Goals.CurrentGoalID = current.ID
	}
	facts := model.FactIndex(db.Facts)
	for _, p := range db.Playbooks {
		v.Playbooks.Total++
		if p.Archived {
			v.Playbooks.Archived++
			continue
		}
		switch {
		case p.Status == model.PlaybookRetired:
			v.Playbooks.Retired++
		case p.Confirmed(facts):
			v.Playbooks.Confirmed++
		default:
			v.Playbooks.Candidates++
			if len(p.Confirmations) > 0 && (p.SourceProblem(facts) != "" || p.ContentProblem() != "") {
				v.Playbooks.NeedsReconfirmation++
			}
		}
	}
	for _, r := range db.Runs {
		v.Runs.Total++
		switch r.Status {
		case model.RunRunning:
			v.Runs.Running++
		case model.RunDone:
			v.Runs.Done++
		case model.RunCanceled:
			v.Runs.Canceled++
		default:
			v.Runs.Failed++
		}
	}

	for _, in := range db.Intents {
		if in.Status != model.StatusRunning {
			continue
		}
		r, ok := runsByID[in.RunID]
		if !ok {
			continue
		}
		if a := runAttentionOf(in, *pulseOf(r), now); a != nil {
			v.RunAttention = append(v.RunAttention, *a)
		}
	}
	for _, in := range db.Intents {
		if in.Status != model.StatusPending && in.Status != model.StatusWaiting {
			continue
		}
		if in.StoppedBy == model.StopActorOperator {
			continue
		}
		r, ok := runsByID[in.RunID]
		if !ok || !r.HandoffRecommended {
			continue
		}
		v.RunAttention = append(v.RunAttention, settledRunAttention(in, r))
	}

	type portGroup struct {
		hosts   map[string]bool
		members []string
	}
	byPort := make(map[string]*portGroup, 8)
	for _, f := range db.Facts {
		if f.Kind != "service" || !observedFact(f, countedObservations) {
			continue
		}
		host, port, ok := serviceHostPort(f.Title)
		if !ok {
			continue
		}
		g := byPort[port]
		if g == nil {
			g = &portGroup{hosts: map[string]bool{}}
			byPort[port] = g
		}
		g.hosts[host] = true
		if len(g.members) < 12 {
			g.members = append(g.members, f.Title)
		}
	}
	for port, g := range byPort {
		hosts := make([]string, 0, len(g.hosts))
		for h := range g.hosts {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		sort.Strings(g.members)
		v.Ports = append(v.Ports, PortGroup{Port: port, Hosts: hosts, Members: g.members})
	}
	sort.Slice(v.Ports, func(i, j int) bool { return v.Ports[i].Port < v.Ports[j].Port })
	if len(v.Ports) > 12 {
		v.Ports = v.Ports[:12]
	}

	type covStat struct {
		services           int
		lastEntered        time.Time
		lastObserved       *time.Time
		observationUnknown int
		lastIntent         string
		open               bool
		running            bool
	}
	byHost := make(map[string]*covStat, 16)
	addHost := func(host string, f model.Fact) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		c := byHost[host]
		if c == nil {
			c = &covStat{}
			byHost[host] = c
		}
		if f.CreatedAt.After(c.lastEntered) {
			c.lastEntered = f.CreatedAt
			c.lastIntent = f.IntentID
		}
		if at, ok := model.FactObservationOrder(f); ok {
			if c.lastObserved == nil || at.After(*c.lastObserved) {
				v := at
				c.lastObserved = &v
			}
		} else {
			c.observationUnknown++
		}
	}
	for _, f := range db.Facts {
		if !observedFact(f, countedObservations) {
			continue
		}
		switch f.Kind {
		case "service":
			if host, _, ok := serviceHostPort(f.Title); ok {
				c := byHost[host]
				if c == nil {
					c = &covStat{}
					byHost[host] = c
				}
				c.services++
				addHost(host, f)
			}
		case "host":
			addHost(f.Title, f)
		}
	}
	for _, in := range db.Intents {
		running := in.Status == model.StatusRunning
		open := in.Status == model.StatusPending
		if !running && !open {
			continue
		}
		text := in.Title + "\n" + in.Description + "\n" + in.Doc
		for host := range byHost {
			if !hostMention(text, host) {
				continue
			}
			c := byHost[host]
			if running {
				c.running = true
			} else {
				c.open = true
			}
		}
	}
	for host, c := range byHost {
		item := CoverageItem{
			Host:               host,
			Services:           c.services,
			ObservationUnknown: c.observationUnknown,
			LastIntent:         c.lastIntent,
			Open:               c.open,
			Running:            c.running,
		}
		if !c.lastEntered.IsZero() {
			at := c.lastEntered
			item.LastEnteredAt = &at
		}
		if c.lastObserved != nil {
			at := *c.lastObserved
			item.LastObservedAt = &at
		}
		v.Coverage = append(v.Coverage, item)
	}
	sort.SliceStable(v.Coverage, func(i, j int) bool {
		if v.Coverage[i].Running != v.Coverage[j].Running {
			return !v.Coverage[i].Running
		}
		if v.Coverage[i].Open != v.Coverage[j].Open {
			return !v.Coverage[i].Open
		}
		a, b := v.Coverage[i].LastEnteredAt, v.Coverage[j].LastEnteredAt
		switch {
		case a == nil && b != nil:
			return true
		case a != nil && b == nil:
			return false
		case a != nil && b != nil && !a.Equal(*b):
			return a.Before(*b)
		}
		return v.Coverage[i].Host < v.Coverage[j].Host
	})
	if len(v.Coverage) > 30 {
		v.Coverage = v.Coverage[:30]
	}
	v.Coordination = coordinationOf(db, limit)
	if len(cov.Cells) > 0 {
		v.CoverageSummary = &CoverageSummary{
			Tested:   cov.Tested,
			Untested: cov.Untested,
			Hosts:    len(cov.Hosts),
		}
		for _, c := range cov.BlindSpots {
			if len(v.CoverageBlindSpots) >= CoverageBlindSpotLimit {
				break
			}
			v.CoverageBlindSpots = append(v.CoverageBlindSpots, CoverageBlindSpot{
				Host:         c.Host,
				SelectorKind: c.SelectorKind,
				Selector:     c.Selector,
				Condition:    c.Condition,
				Fact:         c.Fact,
			})
		}
	}
	return v
}

func hostMention(text, host string) bool {
	text, host = strings.ToLower(text), strings.ToLower(host)
	if host == "" {
		return false
	}
	for from := 0; from+len(host) <= len(text); {
		i := strings.Index(text[from:], host)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(host)
		beforeOK := i == 0 || !hostByte(text[i-1])
		afterOK := end == len(text) || !hostByte(text[end])
		if beforeOK && afterOK {
			return true
		}
		from = i + 1
	}
	return false
}

func hostByte(b byte) bool {
	return b == '.' || b == '-' || b == '_' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

func serviceHostPort(title string) (string, string, bool) {
	t := strings.TrimSpace(title)
	if i := strings.Index(t, "://"); i >= 0 {
		t = t[i+3:]
	}
	if i := strings.IndexAny(t, "/?#"); i >= 0 {
		t = t[:i]
	}
	if h, p, err := net.SplitHostPort(t); err == nil && p != "" {
		return h, p, true
	}
	if i := strings.LastIndex(t, ":"); i > 0 && i < len(t)-1 {
		return t[:i], t[i+1:], true
	}
	return "", "", false
}

func coverageCountedObservations(cov coverage.Coverage, facts map[string]model.Fact) map[string]bool {
	selectorKey := func(c coverage.Cell) string {
		return c.Host + "\x00" + c.SelectorKind + "\x00" + c.Selector
	}
	conditions := make(map[string]map[string]bool)
	for _, cell := range cov.Cells {
		if len(cell.Observations) == 0 || cell.Condition == "" {
			continue
		}
		key := selectorKey(cell)
		if conditions[key] == nil {
			conditions[key] = make(map[string]bool)
		}
		conditions[key][cell.Condition] = true
	}
	counted := make(map[string]bool)
	for _, cell := range cov.Cells {
		if len(cell.Observations) == 0 || len(conditions[selectorKey(cell)]) < 2 {
			continue
		}
		for _, obs := range cell.Observations {
			if facts[obs.Fact].ClaimForm == model.ClaimFormGeneralization {
				counted[obs.Fact] = true
			}
		}
	}
	return counted
}

func observedFact(f model.Fact, counted map[string]bool) bool {
	if f.Withdrawn() {
		return false
	}
	switch f.ClaimForm {
	case model.ClaimFormObservation:
		return true
	case model.ClaimFormGeneralization:
		return counted[f.ID]
	default:
		return false
	}
}

func originOf(o string) string { return model.OriginLabel(o) }

func originRank(o string) int {
	switch originOf(o) {
	case model.OriginDeclared:
		return 0
	case model.OriginDerived:
		return 1
	case model.OriginHeuristic:
		return 2
	default:
		return 3
	}
}
