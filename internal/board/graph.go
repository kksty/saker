package board

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

const GraphVersion = 1

const (
	graphFactsBudget = 192 << 10
	graphNotesBudget = 32 << 10
	graphMaxBytes    = 256 << 10

	graphOpenCap    = 40
	graphRunningCap = 20
	graphParkedCap  = 15
	graphDoneCap    = 30
	graphGoalCap    = 20

	graphTitleRunes   = 160
	graphDescRunes    = 400
	graphSummaryRunes = 240
	graphNoteRunes    = 600
	graphReasonRunes  = 200
)

type Graph struct {
	Context      *TaskContext   `json:"context,omitempty"`
	Version      int            `json:"version"`
	GeneratedAt  time.Time      `json:"generated_at"`
	Scope        string         `json:"scope,omitempty"`
	EvidenceBase string         `json:"evidence_base,omitempty"`
	Goals        []GraphGoal    `json:"goals,omitempty"`
	Intents      GraphIntents   `json:"intents"`
	Facts        []GraphFact    `json:"facts,omitempty"`
	Notes        []GraphNote    `json:"notes,omitempty"`
	Totals       GraphTotals    `json:"totals"`
	Truncated    GraphTruncated `json:"truncated"`
}

type TaskContext struct {
	IntentID      string `json:"intent_id"`
	Prerequisites int    `json:"prerequisites"`
	Manifest      string `json:"manifest"`
	Query         string `json:"query"`
}

type GraphIntents struct {
	Open    []GraphIntent `json:"open,omitempty"`
	Running []GraphIntent `json:"running,omitempty"`
	Parked  []GraphIntent `json:"parked,omitempty"`
	Done    []GraphIntent `json:"done,omitempty"`
}

type GraphIntent struct {
	ID                   string            `json:"id"`
	Title                string            `json:"title"`
	ParentIntentID       string            `json:"parent_intent_id,omitempty"`
	Status               string            `json:"status"`
	Description          string            `json:"description,omitempty"`
	FromFacts            []string          `json:"from_facts,omitempty"`
	Node                 string            `json:"node,omitempty"`
	Run                  string            `json:"run,omitempty"`
	Attempts             int               `json:"attempts,omitempty"`
	ParkReason           string            `json:"park_reason,omitempty"`
	ParkedPremiseFactIDs []string          `json:"parked_premise_fact_ids,omitempty"`
	LastStop             string            `json:"last_stop,omitempty"`
	DoneDeclaredBy       string            `json:"done_declared_by,omitempty"`
	DoneNote             string            `json:"done_note,omitempty"`
	DoneFactIDs          []string          `json:"done_fact_ids,omitempty"`
	DoneRunIDs           []string          `json:"done_run_ids,omitempty"`
	DoneAt               string            `json:"done_at,omitempty"`
	DoneFactClaims       map[string]uint64 `json:"done_fact_claims,omitempty"`
	DoneReceiptStale     bool              `json:"done_receipt_stale,omitempty"`
	DoneReceiptChanged   []string          `json:"done_receipt_changed,omitempty"`
}

type GraphFact struct {
	ID                 string    `json:"id"`
	Kind               string    `json:"kind"`
	Title              string    `json:"title"`
	Label              string    `json:"label,omitempty"`
	Summary            string    `json:"summary,omitempty"`
	EntityRef          string    `json:"entity_ref,omitempty"`
	Withdrawn          bool      `json:"withdrawn,omitempty"`
	DeclaredConfidence string    `json:"declared_confidence,omitempty"`
	Origin             string    `json:"origin,omitempty"`
	Intent             string    `json:"intent,omitempty"`
	Tags               []string  `json:"tags,omitempty"`
	Evidence           []string  `json:"evidence,omitempty"`
	At                 time.Time `json:"at"`
}

type GraphNote struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Summary string    `json:"summary,omitempty"`
	Intent  string    `json:"intent,omitempty"`
	At      time.Time `json:"at"`
}

type GraphGoal struct {
	Closed       bool   `json:"closed,omitempty"`
	ClosedReason string `json:"closed_reason,omitempty"`
	ID           string `json:"id"`
	Statement    string `json:"statement"`
	Start        string `json:"start,omitempty"`
	Quantified   string `json:"quantified_target,omitempty"`
	Met          bool   `json:"met"`
}

type GraphTotals struct {
	Facts   int `json:"facts"`
	Notes   int `json:"notes"`
	Open    int `json:"open"`
	Running int `json:"running"`
	Parked  int `json:"parked"`
	Done    int `json:"done"`
}

type GraphTruncated struct {
	Facts   bool `json:"facts,omitempty"`
	Notes   bool `json:"notes,omitempty"`
	Intents bool `json:"intents,omitempty"`
}

func BuildGraph(db store.DB, scope string) Graph {
	return buildGraph(db, scope, time.Now(), graphFactsBudget, graphNotesBudget)
}

func BuildTaskGraph(db store.DB, scope, intentID string) Graph {
	db.Intents = append([]model.Intent(nil), db.Intents...)
	for i, in := range db.Intents {
		if in.ID == intentID {
			db.Intents = append(append(db.Intents[:i:i], db.Intents[i+1:]...), in)
			break
		}
	}
	g := buildGraph(db, scope, time.Now(), graphFactsBudget, graphNotesBudget, retrieval.TaskSources(db, intentID)...)
	count := 0
	for _, in := range db.Intents {
		if in.ID == intentID {
			count = len(in.FromFactIDs)
		}
	}
	g.Context = &TaskContext{IntentID: intentID, Prerequisites: count, Manifest: ".saker/context.json", Query: "/api/graph?root=intent:" + intentID + "&direction=ancestors&depth=0"}
	g.Goals = nil
	return g
}

func buildGraph(db store.DB, scope string, now time.Time, factsBudget, notesBudget int, pinnedIDs ...string) Graph {
	pinned := map[string]int{}
	for i, id := range pinnedIDs {
		pinned[id] = i + 1
	}
	g := Graph{
		Version:      GraphVersion,
		GeneratedAt:  now,
		Scope:        graphClip(scope, 500),
		EvidenceBase: "case_dir",
	}

	for _, goal := range db.Goals {
		if len(g.Goals) >= graphGoalCap {
			break
		}
		g.Goals = append(g.Goals, GraphGoal{
			Closed: goal.Closed, ClosedReason: goal.ClosedReason,
			ID:         goal.ID,
			Statement:  graphClip(goal.Statement, graphDescRunes),
			Start:      graphClip(goal.Start, graphDescRunes),
			Quantified: graphClip(goal.QuantifiedTarget, graphDescRunes),
			Met:        goal.Met,
		})
	}

	runs := make(map[string]model.Run, len(db.Runs))
	for _, r := range db.Runs {
		runs[r.ID] = r
	}
	generations := model.DispatchGenerations(db.Intents, db.Runs)
	for i := len(db.Intents) - 1; i >= 0; i-- {
		in := db.Intents[i]
		switch in.Status {
		case model.StatusPending:
			g.Totals.Open++
			if len(g.Intents.Open) < graphOpenCap {
				g.Intents.Open = append(g.Intents.Open, graphIntentOf(in, runs, generations[in.ID]))
			}
		case model.StatusRunning:
			g.Totals.Running++
			if len(g.Intents.Running) < graphRunningCap {
				g.Intents.Running = append(g.Intents.Running, graphIntentOf(in, runs, generations[in.ID]))
			}
		case model.StatusParked:
			g.Totals.Parked++
			if len(g.Intents.Parked) < graphParkedCap {
				g.Intents.Parked = append(g.Intents.Parked, graphIntentOf(in, runs, generations[in.ID]))
			}
		case model.StatusDone:
			g.Totals.Done++
			if len(g.Intents.Done) < graphDoneCap {
				g.Intents.Done = append(g.Intents.Done, GraphIntent{
					ID:     in.ID,
					Title:  graphClip(in.Title, graphTitleRunes),
					Status: in.Status,
				})
			}
		}
	}
	if g.Totals.Open > len(g.Intents.Open) ||
		g.Totals.Running > len(g.Intents.Running) ||
		g.Totals.Parked > len(g.Intents.Parked) ||
		g.Totals.Done > len(g.Intents.Done) {
		g.Truncated.Intents = true
	}

	byEvidence := make(map[string]string, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e.URI
	}
	facts := make([]model.Fact, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.Kind != "note" {
			facts = append(facts, f)
		}
	}
	sort.SliceStable(facts, func(i, j int) bool {
		pi, pj := pinned[facts[i].ID], pinned[facts[j].ID]
		if pi != pj && (pi > 0 || pj > 0) {
			if pi == 0 {
				return false
			}
			if pj == 0 {
				return true
			}
			return pi < pj
		}
		ri, rj := graphKindRank(facts[i].Kind), graphKindRank(facts[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if !facts[i].CreatedAt.Equal(facts[j].CreatedAt) {
			return facts[i].CreatedAt.After(facts[j].CreatedAt)
		}
		return facts[i].ID < facts[j].ID
	})
	g.Totals.Facts = len(facts)
	used := 0
	for _, f := range facts {
		row := graphFactOf(f, byEvidence)
		b, err := json.Marshal(row)
		if err != nil {
			continue
		}
		if used+len(b)+2 > factsBudget {
			g.Truncated.Facts = true
			break
		}
		g.Facts = append(g.Facts, row)
		used += len(b) + 2
	}

	notes := make([]model.Fact, 0, 16)
	for i := len(db.Facts) - 1; i >= 0; i-- {
		if db.Facts[i].Kind == "note" {
			notes = append(notes, db.Facts[i])
		}
	}
	g.Totals.Notes = len(notes)
	sort.SliceStable(notes, func(i, j int) bool {
		pi, pj := pinned[notes[i].ID], pinned[notes[j].ID]
		if pi == pj {
			return false
		}
		if pi == 0 {
			return false
		}
		if pj == 0 {
			return true
		}
		return pi < pj
	})
	used = 0
	for _, f := range notes {
		row := GraphNote{
			ID:      f.ID,
			Title:   graphClip(f.Title, graphTitleRunes),
			Summary: graphClip(f.Summary, graphNoteRunes),
			Intent:  f.IntentID,
			At:      f.CreatedAt,
		}
		b, err := json.Marshal(row)
		if err != nil {
			continue
		}
		if used+len(b)+2 > notesBudget {
			g.Truncated.Notes = true
			break
		}
		g.Notes = append(g.Notes, row)
		used += len(b) + 2
	}

	for len(g.Facts) > 0 {
		b, err := json.Marshal(g)
		if err != nil || len(b) <= graphMaxBytes {
			break
		}
		g.Facts = g.Facts[:len(g.Facts)*9/10]
		g.Truncated.Facts = true
	}
	return g
}

func graphIntentOf(in model.Intent, runs map[string]model.Run, generation int) GraphIntent {
	g := GraphIntent{
		ID:             in.ID,
		Title:          graphClip(in.Title, graphTitleRunes),
		ParentIntentID: in.ParentIntentID,
		Status:         in.Status,
		Description:    graphClip(in.Description, graphDescRunes),
		Node:           in.Node,
		Run:            in.RunID,
		Attempts:       generation,
		ParkReason:     graphClip(in.ParkReason, graphReasonRunes),
	}
	g.ParkedPremiseFactIDs = append([]string(nil), in.ParkedPremiseFactIDs...)
	g.FromFacts = append([]string(nil), in.FromFactIDs...)
	g.DoneDeclaredBy = in.DoneDeclaredBy
	g.DoneNote = graphClip(in.DoneNote, graphReasonRunes)
	g.DoneFactIDs = append([]string(nil), in.DoneFactIDs...)
	g.DoneRunIDs = append([]string(nil), in.DoneRunIDs...)
	g.DoneFactClaims = in.DoneFactClaims
	g.DoneReceiptStale = in.DoneReceiptStale
	g.DoneReceiptChanged = append([]string(nil), in.DoneReceiptChanged...)
	if in.DoneAt != nil {
		g.DoneAt = in.DoneAt.Format(time.RFC3339)
	}
	if r, ok := runs[in.RunID]; ok {
		reason := r.StopReason
		if r.Status == model.RunFailed && strings.TrimSpace(r.LastState) != "" {
			reason = r.LastState
		}
		if reason == "" {
			reason = r.LastState
		}
		g.LastStop = graphClip(reason, graphReasonRunes)
	}
	return g
}

func graphFactOf(f model.Fact, byEvidence map[string]string) GraphFact {
	row := GraphFact{
		ID:                 f.ID,
		Kind:               f.Kind,
		Title:              graphClip(f.Title, graphTitleRunes),
		Summary:            graphClip(f.Summary, graphSummaryRunes),
		EntityRef:          f.EntityRef,
		Withdrawn:          f.Withdrawn(),
		DeclaredConfidence: f.DeclaredConfidence,
		Origin:             f.Origin,
		Intent:             f.IntentID,
		Tags:               append([]string(nil), f.Tags...),
		At:                 f.CreatedAt,
	}
	if f.Assumption() {
		row.Label = model.AssumptionLabel
	}
	for _, id := range f.EvidenceIDs {
		if uri, ok := byEvidence[id]; ok && uri != "" {
			uri = strings.TrimPrefix(uri, "./")
			if !strings.HasPrefix(uri, "../") {
				uri = "../" + uri
			}
			row.Evidence = append(row.Evidence, uri)
		}
	}
	return row
}

func graphKindRank(kind string) int {
	switch kind {
	case "host":
		return 0
	case "service":
		return 1
	case "vuln":
		return 2
	case "cred":
		return 3
	case "access":
		return 4
	case "loot":
		return 5
	case "artifact":
		return 6
	default:
		return 7
	}
}

func graphClip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
