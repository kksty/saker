package model

import (
	"fmt"
	"sort"
	"strings"
)

func NormalizePremises(in []Premise) ([]Premise, string) {
	out := make([]Premise, 0, len(in))
	versions := make(map[string]uint64, len(in))
	for _, p := range in {
		p.FactID = strings.TrimSpace(p.FactID)
		if p.FactID == "" {
			return nil, "premises 的 fact_id 不能为空"
		}
		if p.ClaimVersion == 0 {
			return nil, fmt.Sprintf("premises 引用 %s 的版本 v0 无效：缺少具体的 claim_version（必须 >= 1，不能改绑最新版）", p.FactID)
		}
		if prev, ok := versions[p.FactID]; ok {
			if prev != p.ClaimVersion {
				return nil, fmt.Sprintf("premises 对同一事实 %s 指定了不同版本 v%d 与 v%d，请只保留实际使用的那一版", p.FactID, prev, p.ClaimVersion)
			}
			continue
		}
		versions[p.FactID] = p.ClaimVersion
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FactID != out[j].FactID {
			return out[i].FactID < out[j].FactID
		}
		return out[i].ClaimVersion < out[j].ClaimVersion
	})
	return out, ""
}

func CanonicalPremises(in []Premise) []Premise {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[Premise]bool, len(in))
	out := make([]Premise, 0, len(in))
	for _, p := range in {
		p.FactID = strings.TrimSpace(p.FactID)
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FactID != out[j].FactID {
			return out[i].FactID < out[j].FactID
		}
		return out[i].ClaimVersion < out[j].ClaimVersion
	})
	return out
}

func SamePremises(a, b []Premise) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
