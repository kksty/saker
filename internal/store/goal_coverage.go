package store

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
)

func (s *Store) SetGoalCoverageScope(id string, scope *model.GoalCoverage) (model.Goal, error) {
	return s.SetGoalCoverageScopeBy(id, scope, "operator")
}

func (s *Store) SetGoalCoverageScopeBy(id string, scope *model.GoalCoverage, by string) (model.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clean, err := normalizeGoalCoverage(scope)
	if err != nil {
		return model.Goal{}, err
	}
	for i := range s.db.Goals {
		g := &s.db.Goals[i]
		if g.ID != id {
			continue
		}
		g.CoverageScope = clean
		g.UpdatedBy = strings.TrimSpace(by)
		if g.UpdatedBy == "" {
			g.UpdatedBy = "operator"
		}
		if err := s.flush("goal"); err != nil {
			return model.Goal{}, err
		}
		return markGoalReceipt(detachGoal(*g), s.db.Facts), nil
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

func NormalizeGoalCoverage(scope *model.GoalCoverage) (*model.GoalCoverage, error) {
	return normalizeGoalCoverage(scope)
}

func normalizeGoalCoverage(scope *model.GoalCoverage) (*model.GoalCoverage, error) {
	if scope == nil {
		return nil, nil
	}
	out := &model.GoalCoverage{
		Hosts:        cleanCoverageList(scope.Hosts),
		PathPrefixes: cleanCoverageList(scope.PathPrefixes),
		Conditions:   cleanCoverageList(scope.Conditions),
		Waivers:      cleanCoverageList(scope.Waivers),
	}
	for _, p := range out.PathPrefixes {
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("覆盖范围的 path_prefixes 必须以 / 开头（得到 %q）", p)
		}
	}
	if len(out.Hosts)+len(out.PathPrefixes)+len(out.Conditions)+len(out.Waivers) == 0 {
		return nil, nil
	}
	return out, nil
}

func cleanCoverageList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func NormalizeCoverageManifest(m *model.CoverageManifest) (*model.CoverageManifest, error) {
	if m == nil {
		return nil, nil
	}
	mode := strings.ToLower(strings.TrimSpace(m.Mode))
	switch mode {
	case model.CoverageModeAny, model.CoverageModeAll:
	default:
		return nil, fmt.Errorf("coverage_manifest 的 mode 只能是 any|all（得到 %q）", m.Mode)
	}
	source := strings.TrimSpace(m.Source)
	if source == "" {
		return nil, fmt.Errorf("coverage_manifest 的 source 不能为空：写清清单来自哪里")
	}
	var members []model.CoverageMember
	seen := make(map[string]bool)
	for _, mem := range m.Members {
		key := strings.TrimSpace(mem.Key)
		if key == "" {
			continue
		}
		parts := strings.Split(key, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("member key 必须是 host|endpoint|/path、host|prefix|/path 或 host|host|host-id 形式（得到 %q）", key)
		}
		host := strings.TrimSpace(parts[0])
		kind := strings.ToLower(strings.TrimSpace(parts[1]))
		selector := strings.TrimSpace(parts[2])
		if host == "" || kind == "" || selector == "" {
			return nil, fmt.Errorf("member key 的三段都不能为空（得到 %q）", key)
		}
		switch kind {
		case model.ScopeEndpoint, model.ScopePrefix:
			if !strings.HasPrefix(selector, "/") {
				return nil, fmt.Errorf("member %s 的 selector 必须以 / 开头（得到 %q）", kind, selector)
			}
		case model.ScopeHost:
		default:
			return nil, fmt.Errorf("member key 的第 2 段只能是 endpoint|prefix|host（得到 %q）", parts[1])
		}
		norm := host + "|" + kind + "|" + selector
		if seen[norm] {
			return nil, fmt.Errorf("member key 重复：%s", norm)
		}
		seen[norm] = true
		members = append(members, model.CoverageMember{
			Key: norm, Label: strings.TrimSpace(mem.Label), Condition: strings.TrimSpace(mem.Condition),
		})
	}
	if mode == model.CoverageModeAny && len(members) > 0 {
		return nil, fmt.Errorf("mode=any 的清单不带 members：存在性目标不伪装成清单")
	}
	if mode == model.CoverageModeAll && len(members) == 0 {
		return nil, fmt.Errorf("mode=all 的清单至少要有一个 member")
	}
	var excluded []model.CoverageExclusion
	seenEx := make(map[string]bool)
	for _, ex := range m.Excluded {
		key := strings.TrimSpace(ex.Key)
		if !seen[key] {
			return nil, fmt.Errorf("排除项的 key 不在清单成员里：%s", key)
		}
		reason := strings.TrimSpace(ex.Reason)
		if reason == "" {
			return nil, fmt.Errorf("排除项 %s 必须写 reason", key)
		}
		if seenEx[key] {
			return nil, fmt.Errorf("排除项 key 重复：%s", key)
		}
		seenEx[key] = true
		excluded = append(excluded, model.CoverageExclusion{Key: key, Reason: reason})
	}
	sort.SliceStable(members, func(i, j int) bool { return members[i].Key < members[j].Key })
	sort.SliceStable(excluded, func(i, j int) bool { return excluded[i].Key < excluded[j].Key })
	return &model.CoverageManifest{
		Mode: mode, Source: source, Members: members, Excluded: excluded,
	}, nil
}
