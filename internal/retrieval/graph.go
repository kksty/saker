package retrieval

import (
	"fmt"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"sort"
	"strings"
	"time"
)

type GraphQuery struct {
	Session       bool     `json:"session,omitempty"`
	EdgeLimit     int      `json:"-"`
	BoundaryLimit int      `json:"-"`
	MaxBytes      int      `json:"-"`
	Roots         []string `json:"roots,omitempty"`
	Direction     string   `json:"direction,omitempty"`
	Depth         int      `json:"depth"`
	Order         string   `json:"order,omitempty"`
	Projection    string   `json:"projection,omitempty"`
	Cursor        string   `json:"-"`
	Limit         int      `json:"-"`
}
type Edge = store.Relation
type Boundary struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type FactMeta struct {
	ID                    string   `json:"id"`
	NeedsReview           bool     `json:"needs_review"`
	ReviewedClaimVersion  uint64   `json:"reviewed_claim_version"`
	EvidenceCount         int      `json:"evidence_count"`
	RefCount              int      `json:"ref_count"`
	DeclaredEvidence      int      `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths []string `json:"declared_evidence_paths,omitempty"`
	EvidenceIncomplete    bool     `json:"evidence_incomplete,omitempty"`
	EvidenceNote          string   `json:"evidence_note,omitempty"`
}

type GraphPage struct {
	EdgesTotal    int            `json:"edges_total"`
	BoundaryTotal int            `json:"boundary_total"`
	IntentsTotal  int            `json:"intents_total"`
	FactsTotal    int            `json:"facts_total"`
	GoalsTotal    int            `json:"goals_total"`
	Details       []NodeDetail   `json:"details,omitempty"`
	FactMeta      []FactMeta     `json:"fact_meta"`
	Facts         []model.Fact   `json:"facts"`
	Intents       []model.Intent `json:"intents"`
	Goals         []model.Goal   `json:"goals"`
	Edges         []Edge         `json:"edges"`
	Boundary      []Boundary     `json:"boundary"`
	PageInfo
}

const (
	GraphOrderStructural = "structural"
	GraphOrderRecent     = "recent"
	GraphProjectionGraph = "graph"
)

func Graph(s *store.Store, q GraphQuery) (GraphPage, error) {
	if q.Direction != "" && q.Direction != "both" && q.Direction != "ancestors" && q.Direction != "descendants" {
		return GraphPage{}, fmt.Errorf("invalid graph direction")
	}
	if q.Depth < 0 {
		return GraphPage{}, fmt.Errorf("invalid graph depth")
	}
	switch q.Order {
	case "", GraphOrderStructural, GraphOrderRecent:
	default:
		return GraphPage{}, fmt.Errorf("invalid graph order")
	}
	switch q.Projection {
	case "", "full", GraphProjectionGraph:
	default:
		return GraphPage{}, fmt.Errorf("invalid graph projection")
	}
	key := queryKey(struct {
		Type  string
		Query GraphQuery
	}{"graph", q})
	c := cursor{Version: s.Watermark(), Query: key}
	if q.Cursor != "" {
		var err error
		c, err = decode(q.Cursor, key)
		if err != nil {
			return GraphPage{}, err
		}
	}
	roots := []string{}
	for _, id := range q.Roots {
		if !strings.Contains(id, ":") {
			if strings.HasPrefix(id, "in_") {
				id = "intent:" + id
			} else {
				id = "fact:" + id
			}
		}
		roots = append(roots, id)
	}
	db, used, e := s.ReadNeighborhood(c.Version, roots, q.Direction, q.Depth)
	if e != nil {
		return GraphPage{}, e
	}
	if !used {
		db, e = s.ReadAt(c.Version)
		if e != nil {
			return GraphPage{}, e
		}
	}
	facts := db.Facts
	if q.Session {
		facts = append([]model.Fact(nil), facts...)
		s.ProjectSessionFacts(facts)
	}
	nodes := map[string]any{}
	for _, fact := range facts {
		nodes["fact:"+fact.ID] = fact
	}
	for _, intent := range db.Intents {
		nodes["intent:"+intent.ID] = intent
	}
	for _, goal := range db.Goals {
		nodes["goal:"+goal.ID] = goal
	}
	edges := GraphRelations(db)
	adj := map[string][]string{}
	for _, edge := range edges {
		if q.Direction != "ancestors" {
			adj[edge.Source] = append(adj[edge.Source], edge.Target)
		}
		if q.Direction != "descendants" {
			adj[edge.Target] = append(adj[edge.Target], edge.Source)
		}
	}
	selected := map[string]bool{}
	if len(q.Roots) == 0 {
		for id := range nodes {
			selected[id] = true
		}
	} else {
		type step struct {
			id    string
			depth int
		}
		queue := []step{}
		for _, id := range q.Roots {
			if !strings.Contains(id, ":") {
				if strings.HasPrefix(id, "in_") {
					id = "intent:" + id
				} else {
					id = "fact:" + id
				}
			}
			queue = append(queue, step{id, 0})
			selected[id] = true
		}
		for head := 0; head < len(queue); head++ {
			v := queue[head]
			if q.Depth > 0 && v.depth >= q.Depth {
				continue
			}
			for _, id := range adj[v.id] {
				if !selected[id] {
					selected[id] = true
					queue = append(queue, step{id, v.depth + 1})
				}
			}
		}
	}
	ids := []string{}
	for id := range selected {
		if _, ok := nodes[id]; ok {
			ids = append(ids, id)
		}
	}
	reviews := db.Reviews
	if db.ReadExistence != nil {
		reviews = s.Reviews("")
	}
	byFact := reviewsByFact(reviews)
	factMeta := map[string]FactMeta{}
	for _, id := range ids {
		if f, ok := nodes[id].(model.Fact); ok {
			factMeta[id] = factMetaOf(f, byFact[f.ID])
			f.PendingEvidence = nil
			nodes[id] = f
		}
	}
	ids = orderGraphIDs(q, db, ids)
	if q.Projection == GraphProjectionGraph {
		for id, node := range nodes {
			if f, ok := node.(model.Fact); ok {
				nodes[id] = graphProjectedFact(f)
			}
		}
	}
	return paginateGraph(db, nodes, edges, selected, ids, c, q, factMeta)
}

func GraphRelations(db store.DB) []Edge {
	edges := []Edge{}
	for _, f := range db.Facts {
		if f.IntentID != "" {
			edges = append(edges, Edge{Source: "intent:" + f.IntentID, Target: "fact:" + f.ID, Kind: "produces"})
		}
	}
	for _, in := range db.Intents {
		for _, id := range in.FromFactIDs {
			edges = append(edges, Edge{Source: "fact:" + id, Target: "intent:" + in.ID, Kind: "premise"})
		}
		for _, id := range in.ContextFactIDs {
			edges = append(edges, Edge{Source: "fact:" + id, Target: "intent:" + in.ID, Kind: "reference"})
		}
		for _, id := range in.PinnedFactIDs {
			edges = append(edges, Edge{Source: "fact:" + id, Target: "intent:" + in.ID, Kind: "pin"})
		}
	}
	for _, f := range db.Facts {
		for _, p := range f.Premises {
			edges = append(edges, Edge{Source: "fact:" + p.FactID, Target: "fact:" + f.ID, Kind: "premise"})
		}
	}
	for _, g := range db.Goals {
		for _, id := range g.From {
			edges = append(edges, Edge{Source: "fact:" + id, Target: "goal:" + g.ID, Kind: "supports"})
		}
	}
	if len(db.ReadEdges) > 0 {
		known := map[string]bool{}
		for _, edge := range edges {
			known[edge.Source+"\x00"+edge.Target+"\x00"+edge.Kind] = true
		}
		for _, edge := range db.ReadEdges {
			key := edge.Source + "\x00" + edge.Target + "\x00" + edge.Kind
			if !known[key] {
				edges = append(edges, edge)
				known[key] = true
			}
		}
	}
	return edges
}

func graphProjectedFact(f model.Fact) model.Fact {
	f.Doc = ""
	f.EvidenceIDs = nil
	f.Refs = nil
	f.Tags = nil
	return f
}

func orderGraphIDs(q GraphQuery, db store.DB, ids []string) []string {
	switch q.Order {
	case GraphOrderStructural:
		depths := deriveGraphDepths(db)
		created, rank := graphNodeTimes(db)
		sort.Slice(ids, func(i, j int) bool {
			a, b := ids[i], ids[j]
			if da, dbDepth := depths.of(a), depths.of(b); da != dbDepth {
				return da < dbDepth
			}
			if rank[a] != rank[b] {
				return rank[a] < rank[b]
			}
			ca, cb := created[a], created[b]
			az, bz := ca.IsZero(), cb.IsZero()
			if az != bz {
				return bz
			}
			if !ca.Equal(cb) {
				return ca.After(cb)
			}
			return a < b
		})
	case GraphOrderRecent:
		created, _ := graphNodeTimes(db)
		sort.Slice(ids, func(i, j int) bool {
			a, b := ids[i], ids[j]
			ca, cb := created[a], created[b]
			az, bz := ca.IsZero(), cb.IsZero()
			if az != bz {
				return bz
			}
			if !ca.Equal(cb) {
				return ca.After(cb)
			}
			return a < b
		})
	default:
		sort.Strings(ids)
	}
	return ids
}

func graphNodeTimes(db store.DB) (map[string]time.Time, map[string]int) {
	created := make(map[string]time.Time, len(db.Facts)+len(db.Intents)+len(db.Goals))
	rank := make(map[string]int, len(created))
	for _, f := range db.Facts {
		id := "fact:" + f.ID
		created[id], rank[id] = f.CreatedAt, 0
	}
	for _, in := range db.Intents {
		id := "intent:" + in.ID
		created[id], rank[id] = in.CreatedAt, 1
	}
	for _, g := range db.Goals {
		id := "goal:" + g.ID
		created[id], rank[id] = g.CreatedAt, 2
	}
	return created, rank
}

func graphNodeID(id string) string {
	if i := strings.IndexByte(id, ':'); i >= 0 {
		return id[i+1:]
	}
	return id
}

type graphDepths struct {
	step map[string]int
	fact map[string]int
	goal int
}

func (d graphDepths) of(id string) int {
	switch {
	case strings.HasPrefix(id, "intent:"):
		if depth := d.step[graphNodeID(id)]; depth > 0 {
			return depth
		}
		return 1
	case strings.HasPrefix(id, "goal:"):
		if d.goal > 0 {
			return d.goal
		}
		return 1
	default:
		if depth := d.fact[graphNodeID(id)]; depth > 0 {
			return depth
		}
		return 1
	}
}

func deriveGraphDepths(db store.DB) graphDepths {
	factsOut := map[string][]string{}
	for _, f := range db.Facts {
		if f.IntentID != "" {
			factsOut[f.IntentID] = append(factsOut[f.IntentID], f.ID)
		}
	}
	ordered := append([]model.Intent(nil), db.Intents...)
	sort.Slice(ordered, func(i, j int) bool {
		if !ordered[i].CreatedAt.Equal(ordered[j].CreatedAt) {
			return ordered[i].CreatedAt.Before(ordered[j].CreatedAt)
		}
		return ordered[i].ID < ordered[j].ID
	})
	out := graphDepths{step: map[string]int{}, fact: map[string]int{}}
	for _, in := range ordered {
		depth := 1
		for _, id := range in.FromFactIDs {
			src := out.fact[id]
			if src == 0 {
				src = 1
			}
			if src+1 > depth {
				depth = src + 1
			}
		}
		out.step[in.ID] = depth
		for _, id := range factsOut[in.ID] {
			if _, ok := out.fact[id]; !ok {
				out.fact[id] = depth + 1
			}
		}
	}
	out.goal = 1
	if len(db.Facts) > 0 {
		maxFactDepth := 0
		for _, depth := range out.fact {
			if depth > maxFactDepth {
				maxFactDepth = depth
			}
		}
		out.goal = maxFactDepth + 1
	}
	return out
}

type Impact struct {
	IntentsTotal int      `json:"intents_total"`
	GoalsTotal   int      `json:"goals_total"`
	Query        string   `json:"query,omitempty"`
	Fact         string   `json:"fact"`
	Intents      []string `json:"intents"`
	Goals        []string `json:"goals"`
}

func Impacts(db store.DB, ids []string) []Impact {
	dependents := map[string][]string{}
	produced := map[string][]string{}
	goals := map[string][]string{}
	for _, in := range db.Intents {
		for _, id := range in.FromFactIDs {
			dependents[id] = append(dependents[id], in.ID)
		}
	}
	for _, f := range db.Facts {
		produced[f.IntentID] = append(produced[f.IntentID], f.ID)
	}
	for _, g := range db.Goals {
		for _, id := range g.From {
			goals[id] = append(goals[id], g.ID)
		}
	}
	out := []Impact{}
	for _, id := range ids {
		v := Impact{Fact: id, Intents: []string{}, Goals: []string{}}
		queue := []string{id}
		seenFacts := map[string]bool{id: true}
		seenIntents := map[string]bool{}
		seenGoals := map[string]bool{}
		for head := 0; head < len(queue); head++ {
			for _, g := range goals[queue[head]] {
				if !seenGoals[g] {
					v.Goals = append(v.Goals, g)
					seenGoals[g] = true
				}
			}
			for _, in := range dependents[queue[head]] {
				if seenIntents[in] {
					continue
				}
				seenIntents[in] = true
				v.Intents = append(v.Intents, in)
				for _, f := range produced[in] {
					if !seenFacts[f] {
						seenFacts[f] = true
						queue = append(queue, f)
					}
				}
			}
		}
		v.IntentsTotal = len(v.Intents)
		v.GoalsTotal = len(v.Goals)
		out = append(out, v)
	}
	return out
}
