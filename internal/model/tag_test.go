package model

import (
	"reflect"
	"testing"
)

func TestTagKeyAndNormalizeTagsUseTrimmedCaseFoldedKeys(t *testing.T) {
	if got := TagKey("  Redis  "); got != "redis" {
		t.Fatalf("TagKey = %q, want redis", got)
	}
	if got := TagKey(" \t "); got != "" {
		t.Fatalf("blank TagKey = %q, want empty", got)
	}
	got := NormalizeTags([]string{" Redis ", "redis", "REDIS", "", " Auth ", "AUTH"}, 0)
	if want := []string{"Redis", "Auth"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeTags = %#v, want %#v", got, want)
	}
	limited := NormalizeTags([]string{"a", "A", "b", "c", "d"}, 3)
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(limited, want) {
		t.Fatalf("limited NormalizeTags = %#v, want %#v", limited, want)
	}
	if NormalizeTags(nil, 0) != nil {
		t.Fatal("nil tags must stay nil")
	}
}

func TestNormalizePatternTrimsKindEntityAndTagsWithoutReordering(t *testing.T) {
	in := &ExperiencePattern{
		Nodes: []PatternNode{
			{Name: "source", Type: "fact", Kind: " VULN ", EntityVar: " target ", Tags: []string{" Observed ", "observed", " A "}},
			{Name: "step", Type: "intent"},
		},
		Edges: []PatternEdge{{Source: "source", Target: "step", Kind: "premise"}},
	}
	got := NormalizePattern(in)
	if got == in || got.Nodes[0].Kind != "vuln" || got.Nodes[0].EntityVar != "target" {
		t.Fatalf("pattern not normalized: %+v", got.Nodes[0])
	}
	if want := []string{"Observed", "A"}; !reflect.DeepEqual(got.Nodes[0].Tags, want) {
		t.Fatalf("pattern tags = %#v, want %#v", got.Nodes[0].Tags, want)
	}
	if in.Nodes[0].Kind != " VULN " || len(in.Nodes[0].Tags) != 3 {
		t.Fatal("NormalizePattern mutated its input")
	}
	if NormalizePattern(nil) != nil {
		t.Fatal("nil pattern must stay nil")
	}
}
