package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kksty/saker/internal/model"
)

var ErrIntentGraphCycle = errors.New("图谱会出现环：事实—意图边只能沿已记录意图前进")

func (s *Store) snapshotPremiseClaimsLocked(in *model.Intent) {
	if len(in.FromFactIDs) == 0 {
		in.FromFactClaims = nil
		return
	}
	claims := make(map[string]uint64, len(in.FromFactIDs))
	for _, id := range in.FromFactIDs {
		r, ok := s.records[recordKey("fact", id)]
		if !ok {
			continue
		}
		claims[id] = r.value.(model.Fact).ClaimVersion
	}
	if len(claims) == 0 {
		claims = nil
	}
	in.FromFactClaims = claims
}

func PremiseClaimsChanged(in model.Intent, facts map[string]model.Fact) []string {
	if len(in.FromFactClaims) == 0 || len(in.FromFactIDs) == 0 {
		return nil
	}
	var changed []string
	for _, id := range in.FromFactIDs {
		snapshot, ok := in.FromFactClaims[id]
		if !ok {
			continue
		}
		f, exists := facts[id]
		if exists && f.ClaimVersion != snapshot {
			changed = append(changed, id)
		}
	}
	return changed
}

func (s *Store) intentGraphCycleLocked() (string, bool) {
	adj := map[string][]string{}
	link := func(from, to string) {
		for _, existing := range adj[from] {
			if existing == to {
				return
			}
		}
		adj[from] = append(adj[from], to)
	}
	for _, in := range s.db.Intents {
		owner := "intent:" + in.ID
		for _, id := range in.FromFactIDs {
			link("fact:"+id, owner)
		}
	}
	for _, f := range s.db.Facts {
		if f.IntentID != "" {
			link("intent:"+f.IntentID, "fact:"+f.ID)
		}
	}
	const (
		unvisited = 0
		active    = 1
		done      = 2
	)
	color := make(map[string]int, len(adj))
	var stack []string
	var visit func(string) (string, bool)
	visit = func(node string) (string, bool) {
		color[node] = active
		stack = append(stack, node)
		for _, next := range adj[node] {
			switch color[next] {
			case active:
				from := 0
				for i, id := range stack {
					if id == next {
						from = i
						break
					}
				}
				path := append(append([]string(nil), stack[from:]...), next)
				return strings.Join(path, " → "), true
			case unvisited:
				if path, cyclic := visit(next); cyclic {
					return path, true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = done
		return "", false
	}
	for node := range adj {
		if color[node] == unvisited {
			if path, cyclic := visit(node); cyclic {
				return path, true
			}
		}
	}
	return "", false
}

func (s *Store) validateIntentStructureLocked(row *model.Intent, previous model.Intent) error {
	row.ParentIntentID = strings.TrimSpace(row.ParentIntentID)
	if row.ParentIntentID != previous.ParentIntentID {
		if err := s.validateIntentParentLocked(row.ID, row.ParentIntentID); err != nil {
			*row = previous
			return err
		}
	}
	structural := !slices.Equal(row.FromFactIDs, previous.FromFactIDs)
	if !structural {
		return nil
	}
	s.snapshotPremiseClaimsLocked(row)
	if path, cyclic := s.intentGraphCycleLocked(); cyclic {
		*row = previous
		return fmt.Errorf("%w（%s）", ErrIntentGraphCycle, path)
	}
	return nil
}
