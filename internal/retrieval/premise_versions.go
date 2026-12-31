package retrieval

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// premiseVersionNode is the identity of one recorded assertion. A fact ID alone
// is not enough: a derivation recorded against A@v1 must not be continued
// through A@v2's premises.
type premiseVersionNode struct {
	FactID       string
	ClaimVersion uint64
}

type premiseVersionGraph struct {
	// facts are all assertion versions we can actually read (current + history).
	facts map[premiseVersionNode]model.Fact
	// current is used only to label a path node's state versus the current row.
	current map[string]model.Fact
	// adj runs from a recorded premise (dependency) to the assertions that
	// declared that exact dependency version.
	adj map[premiseVersionNode][]premiseVersionNode
}

func newPremiseVersionGraph(s *store.Store, db store.DB, snapshotSeq uint64) *premiseVersionGraph {
	g := &premiseVersionGraph{
		facts:   map[premiseVersionNode]model.Fact{},
		current: map[string]model.Fact{},
		adj:     map[premiseVersionNode][]premiseVersionNode{},
	}
	add := func(f model.Fact) {
		if f.ID == "" || f.ClaimVersion == 0 {
			return
		}
		node := premiseVersionNode{FactID: f.ID, ClaimVersion: f.ClaimVersion}
		if _, exists := g.facts[node]; !exists {
			g.facts[node] = f
		}
	}
	for _, f := range db.Facts {
		g.current[f.ID] = f
		add(f)
	}
	if s != nil {
		for _, f := range db.Facts {
			snap, ok := s.FactHistorySnapshot(f.ID)
			if !ok {
				continue
			}
			for _, change := range snap.Changes {
				if change.Seq > snapshotSeq || change.Operation == "move" || change.Operation == "delete" || len(change.Value) == 0 {
					continue
				}
				var row model.Fact
				if json.Unmarshal(change.Value, &row) != nil || row.ID != f.ID || row.ClaimVersion == 0 {
					continue
				}
				if cur, ok := g.current[row.ID]; ok && cur.ClaimVersion == row.ClaimVersion {
					continue
				}
				g.facts[premiseVersionNode{FactID: row.ID, ClaimVersion: row.ClaimVersion}] = row
			}
		}
	}
	for dependent, f := range g.facts {
		for _, p := range f.Premises {
			if strings.TrimSpace(p.FactID) == "" || p.ClaimVersion == 0 {
				continue
			}
			from := premiseVersionNode{FactID: p.FactID, ClaimVersion: p.ClaimVersion}
			g.adj[from] = append(g.adj[from], dependent)
		}
	}
	for from := range g.adj {
		sort.Slice(g.adj[from], func(i, j int) bool {
			a, b := g.adj[from][i], g.adj[from][j]
			if a.FactID != b.FactID {
				return a.FactID < b.FactID
			}
			return a.ClaimVersion < b.ClaimVersion
		})
	}
	return g
}

func (g *premiseVersionGraph) nodeState(node premiseVersionNode) string {
	cur, currentKnown := g.current[node.FactID]
	if _, exists := g.facts[node]; !exists {
		if !currentKnown {
			return PremiseStateMissingFact
		}
		return PremiseStateMissingVersion
	}
	f := g.facts[node]
	if f.Withdrawn() {
		return PremiseStateWithdrawn
	}
	if !currentKnown {
		return PremiseStateMissingFact
	}
	if cur.ClaimVersion != node.ClaimVersion {
		return PremiseStateChanged
	}
	return PremiseStateCurrent
}

func (g *premiseVersionGraph) shortestPath(from, to premiseVersionNode) []premiseVersionNode {
	if from == to || from.FactID == "" || to.FactID == "" || from.ClaimVersion == 0 || to.ClaimVersion == 0 {
		return nil
	}
	parent := map[premiseVersionNode]premiseVersionNode{}
	seen := map[premiseVersionNode]bool{from: true}
	queue := []premiseVersionNode{from}
	depth := 0
	for len(queue) > 0 && depth < compareMaxHops {
		next := make([]premiseVersionNode, 0, len(queue))
		for _, cur := range queue {
			for _, dependent := range g.adj[cur] {
				if seen[dependent] {
					continue
				}
				seen[dependent] = true
				parent[dependent] = cur
				if dependent == to {
					path := []premiseVersionNode{dependent}
					for node := dependent; node != from; {
						node = parent[node]
						path = append(path, node)
					}
					for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
						path[i], path[j] = path[j], path[i]
					}
					return path
				}
				next = append(next, dependent)
			}
		}
		queue = next
		depth++
	}
	return nil
}

func (g *premiseVersionGraph) comparePath(nodes []premiseVersionNode) ComparePath {
	out := ComparePath{
		Nodes:             make([]string, 0, len(nodes)),
		Edges:             make([]Edge, 0, len(nodes)-1),
		Hops:              len(nodes) - 1,
		NodeClaimVersions: make([]uint64, 0, len(nodes)),
		NodeStates:        make([]string, 0, len(nodes)),
		Gaps:              []string{},
		Note: "只沿事实显式声明的 premise 边（方向为 前提事实→派生事实）：每一跳按声明时的 (fact_id, claim_version) 读取该版本的前提；版本缺失保留为未知并列出缺口，不用当前版本补齐。" +
			"未声明前提的事实不列入、保持未知。",
	}
	for i, node := range nodes {
		out.Nodes = append(out.Nodes, "fact:"+node.FactID)
		out.NodeClaimVersions = append(out.NodeClaimVersions, node.ClaimVersion)
		state := g.nodeState(node)
		out.NodeStates = append(out.NodeStates, state)
		switch state {
		case PremiseStateMissingFact:
			out.Gaps = append(out.Gaps, "路径缺口：事实 "+node.FactID+" 不在当前账本，无法读取其断言 v"+strconv.FormatUint(node.ClaimVersion, 10)+" 的前提。")
		case PremiseStateMissingVersion:
			out.Gaps = append(out.Gaps, "路径缺口：事实 "+node.FactID+" 的断言 v"+strconv.FormatUint(node.ClaimVersion, 10)+" 不在当前账本记录或历史中，无法读取该版本内容；保留声明时的版本，不用当前版本代替。")
		case PremiseStateWithdrawn:
			out.Gaps = append(out.Gaps, "路径缺口：事实 "+node.FactID+" 的断言 v"+strconv.FormatUint(node.ClaimVersion, 10)+" 已撤回，不能作为该历史推导的依据。")
		}
		if i > 0 {
			prev := nodes[i-1]
			out.Edges = append(out.Edges, Edge{
				Source: "fact:" + prev.FactID,
				Target: "fact:" + node.FactID,
				Kind:   "premise",
			})
		}
	}
	if len(nodes) > 2 {
		out.Note += "本路径经过中间事实，是间接关联（经中间事实的前提链），不能当作直接引用。"
	}
	return out
}

func premiseVersionPaths(s *store.Store, db store.DB, left, right premiseVersionNode, snapshotSeq uint64) []ComparePath {
	g := newPremiseVersionGraph(s, db, snapshotSeq)
	if path := g.shortestPath(left, right); len(path) > 0 {
		return []ComparePath{g.comparePath(path)}
	}
	if path := g.shortestPath(right, left); len(path) > 0 {
		return []ComparePath{g.comparePath(path)}
	}
	return []ComparePath{}
}
