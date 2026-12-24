package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const graphFile = ".saker/graph.json"

func writeGraph(workDir string, db store.DB, scope string, focus ...string) bool {
	return writeGraphFiles(workDir, "", db, scope, focus...) == nil
}

func writeGraphFiles(workDir, prefix string, db store.DB, scope string, focus ...string) error {
	projected := decisionDB(db)
	var g board.Graph
	if len(focus) > 0 {
		g = board.BuildTaskGraph(projected, scope, focus[0])
		g.Context.Manifest = path.Join(prefix, ".saker/context.json")
		if err := writeTaskManifest(workDir, prefix, db, focus[0]); err != nil {
			return err
		}
	} else {
		g = board.BuildGraph(projected, scope)
	}
	target := filepath.Join(workDir, filepath.FromSlash(graphFile))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return writeJSONFileAtomic(target, g)
}

func decisionDB(db store.DB) store.DB {
	kept := make([]model.Fact, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.Withdrawn() {
			continue
		}
		kept = append(kept, f)
	}
	db.Facts = kept
	return db
}

const (
	premiseRecorded  = "recorded"
	premiseWithdrawn = "withdrawn"
	premiseMissing   = "missing"
)

func writeTaskManifest(workDir, prefix string, db store.DB, intentID string) error {
	type ref struct {
		ID        string           `json:"id"`
		Version   uint64           `json:"version"`
		State     string           `json:"state"`
		AppliesTo *model.FactScope `json:"applies_to,omitempty"`
	}
	byID := map[string]model.Fact{}
	versions := map[string]uint64{}
	for _, f := range db.Facts {
		byID[f.ID] = f
	}
	if db.Memory != nil {
		for _, c := range db.Memory.History {
			if c.Kind == "fact" {
				versions[c.ID] = c.Version
			}
		}
	}
	refs := []ref{}
	for _, in := range db.Intents {
		if in.ID == intentID {
			for _, id := range in.FromFactIDs {
				state := premiseRecorded
				f, ok := byID[id]
				if !ok {
					state = premiseMissing
				} else if f.Withdrawn() {
					state = premiseWithdrawn
				}
				fact := byID[id]
				refs = append(refs, ref{id, versions[id], state, fact.AppliesTo})
			}
		}
	}
	dir := filepath.Join(workDir, ".saker", "context")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	pages := []string{}
	for start := 0; start < len(refs); start += 128 {
		end := start + 128
		if end > len(refs) {
			end = len(refs)
		}
		name := fmt.Sprintf("premises-%04d.json", len(pages)+1)
		raw, err := json.Marshal(refs[start:end])
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			return err
		}
		pages = append(pages, path.Join(prefix, ".saker/context", name))
	}
	keep := map[string]bool{}
	for _, rel := range pages {
		keep[filepath.Base(rel)] = true
	}
	if err := pruneStalePages(dir, "premises-*.json", keep); err != nil {
		return err
	}
	manifest := map[string]any{"intent_id": intentID, "prerequisites_total": len(refs), "pages": pages, "graph_query": "/api/graph?root=intent:" + intentID + "&direction=ancestors&depth=0", "fact_query": "/api/facts?intent=" + intentID, "snapshot": true}
	if db.Memory != nil {
		manifest["epoch"] = db.Memory.Epoch
		manifest["seq"] = db.Memory.Seq
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(workDir, ".saker", "context.json"), raw, 0600)
}
