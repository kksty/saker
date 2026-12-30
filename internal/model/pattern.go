package model

import "strings"

func NormalizePattern(p *ExperiencePattern) *ExperiencePattern {
	if p == nil {
		return nil
	}
	out := &ExperiencePattern{
		Nodes: make([]PatternNode, len(p.Nodes)),
		Edges: append([]PatternEdge(nil), p.Edges...),
	}
	for i, node := range p.Nodes {
		node.Kind = strings.ToLower(strings.TrimSpace(node.Kind))
		node.EntityVar = strings.TrimSpace(node.EntityVar)
		node.Tags = NormalizeTags(node.Tags, 0)
		if len(node.Tags) == 0 {
			node.Tags = nil
		}
		out.Nodes[i] = node
	}
	return out
}
