package board

import (
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
)

const (
	EntityScopeOwn     = "own"
	EntityScopeOther   = "other"
	EntityScopeUnknown = "unknown"
)

func TargetEntityRefs(in model.Intent, facts map[string]model.Fact) map[string]bool {
	set := map[string]bool{}
	for _, ref := range in.InterestEntityRefs {
		if ref = strings.TrimSpace(ref); ref != "" {
			set[ref] = true
		}
	}
	if len(set) > 0 {
		return set
	}
	add := func(ids []string) {
		for _, id := range ids {
			if f, ok := facts[id]; ok {
				if ref := strings.TrimSpace(f.EntityRef); ref != "" {
					set[ref] = true
				}
			}
		}
	}
	add(in.FromFactIDs)
	if len(set) > 0 {
		return set
	}
	add(in.ContextFactIDs)
	add(in.PinnedFactIDs)
	return set
}

func TargetEntityRefList(in model.Intent, facts map[string]model.Fact) []string {
	set := TargetEntityRefs(in, facts)
	out := make([]string, 0, len(set))
	for ref := range set {
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

func FactEntityScope(f model.Fact, target map[string]bool) string {
	if strings.TrimSpace(f.EntityRef) == "" {
		return EntityScopeUnknown
	}
	if target[f.EntityRef] {
		return EntityScopeOwn
	}
	return EntityScopeOther
}
