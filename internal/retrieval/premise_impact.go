package retrieval

import (
	"sort"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type PremiseHop struct {
	FromFactID             string `json:"from_fact_id"`
	ToFactID               string `json:"to_fact_id"`
	ReferencedClaimVersion uint64 `json:"referenced_claim_version"`
	CurrentClaimVersion    uint64 `json:"current_claim_version,omitempty"`
	State                  string `json:"state"`
}

type PremiseDependent struct {
	FactID                  string            `json:"fact_id"`
	Title                   string            `json:"title,omitempty"`
	Kind                    string            `json:"kind,omitempty"`
	ClaimVersion            uint64            `json:"claim_version"`
	ReferencedClaimVersions map[string]uint64 `json:"referenced_claim_versions,omitempty"`
	Path                    []PremiseHop      `json:"path"`
}

type PremiseImpact struct {
	Target   string             `json:"target"`
	Direct   []PremiseDependent `json:"direct"`
	Indirect []PremiseDependent `json:"indirect"`
	Note     string             `json:"note"`
}

func PremiseImpactOf(db store.DB, targetID string) PremiseImpact {
	out := PremiseImpact{
		Target: targetID, Direct: []PremiseDependent{}, Indirect: []PremiseDependent{},
		Note: "只沿事实显式声明的 premise 边（fact→fact）计算直接与间接推导关联；意图挂载、产出、同一运行或摘要相近都不构成已知依赖。未记录 premises 的事实不列入，保持未知。",
	}
	facts := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		facts[f.ID] = f
	}
	type edge struct {
		from    string
		to      string
		version uint64
	}
	adj := map[string][]edge{}
	for _, f := range db.Facts {
		for _, p := range f.Premises {
			adj[p.FactID] = append(adj[p.FactID], edge{from: p.FactID, to: f.ID, version: p.ClaimVersion})
		}
	}
	for id := range adj {
		sort.Slice(adj[id], func(i, j int) bool {
			if adj[id][i].to != adj[id][j].to {
				return adj[id][i].to < adj[id][j].to
			}
			return adj[id][i].version < adj[id][j].version
		})
	}
	hop := func(e edge) PremiseHop {
		h := PremiseHop{FromFactID: e.from, ToFactID: e.to, ReferencedClaimVersion: e.version}
		cur, ok := facts[e.from]
		switch {
		case !ok:
			h.State = PremiseStateMissingFact
		case cur.ClaimVersion == e.version && cur.Withdrawn():
			h.CurrentClaimVersion = cur.ClaimVersion
			h.State = PremiseStateWithdrawn
		case cur.Withdrawn():
			h.CurrentClaimVersion = cur.ClaimVersion
			h.State = PremiseStateWithdrawn
		case cur.ClaimVersion != e.version:
			h.CurrentClaimVersion = cur.ClaimVersion
			h.State = PremiseStateChanged
		default:
			h.CurrentClaimVersion = cur.ClaimVersion
			h.State = PremiseStateCurrent
		}
		return h
	}
	dependent := func(target string, e edge, path []PremiseHop) PremiseDependent {
		to := facts[e.to]
		dep := PremiseDependent{
			FactID: e.to, Title: to.Title, Kind: to.Kind, ClaimVersion: to.ClaimVersion,
			Path: path,
		}
		if e.from == target {
			if dep.ReferencedClaimVersions == nil {
				dep.ReferencedClaimVersions = map[string]uint64{}
			}
			dep.ReferencedClaimVersions[target] = e.version
		}
		return dep
	}
	directIDs := map[string]bool{}
	directEdges := map[string]edge{}
	for _, e := range adj[targetID] {
		if e.to == targetID || directIDs[e.to] {
			continue
		}
		directIDs[e.to] = true
		directEdges[e.to] = e
		out.Direct = append(out.Direct, dependent(targetID, e, []PremiseHop{hop(e)}))
	}
	sort.Slice(out.Direct, func(i, j int) bool { return out.Direct[i].FactID < out.Direct[j].FactID })
	type frontierItem struct {
		id   string
		path []PremiseHop
	}
	visited := map[string]bool{targetID: true}
	frontier := []frontierItem{}
	for id := range directIDs {
		visited[id] = true
		frontier = append(frontier, frontierItem{id: id, path: []PremiseHop{hop(directEdges[id])}})
	}
	sort.Slice(frontier, func(i, j int) bool { return frontier[i].id < frontier[j].id })
	for len(frontier) > 0 {
		next := []frontierItem{}
		for _, item := range frontier {
			for _, e := range adj[item.id] {
				if visited[e.to] {
					continue
				}
				visited[e.to] = true
				path := append(append([]PremiseHop(nil), item.path...), hop(e))
				out.Indirect = append(out.Indirect, dependent(targetID, e, path))
				next = append(next, frontierItem{id: e.to, path: path})
			}
		}
		frontier = next
	}
	sort.Slice(out.Indirect, func(i, j int) bool {
		if out.Indirect[i].FactID != out.Indirect[j].FactID {
			return out.Indirect[i].FactID < out.Indirect[j].FactID
		}
		return len(out.Indirect[i].Path) < len(out.Indirect[j].Path)
	})
	return out
}
