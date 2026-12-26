package store

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestSetGoalCoverageScopeNormalizesAndClears(t *testing.T) {
	s := open(t)
	g, err := s.AddGoal(model.Goal{Statement: "goal"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		Hosts:        []string{" 10.0.0.5 ", "", "10.0.0.5"},
		PathPrefixes: []string{"/web/", " /web/ ", ""},
		Conditions:   []string{"auth=anonymous", "auth=anonymous"},
		Waivers:      []string{" cell:b ", "cell:b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := &model.GoalCoverage{
		Hosts:        []string{"10.0.0.5"},
		PathPrefixes: []string{"/web/"},
		Conditions:   []string{"auth=anonymous"},
		Waivers:      []string{"cell:b"},
	}
	if saved.CoverageScope == nil {
		t.Fatalf("scope not saved: %+v", saved)
	}
	if got := saved.CoverageScope; len(got.Hosts) != 1 || got.Hosts[0] != want.Hosts[0] ||
		len(got.PathPrefixes) != 1 || got.PathPrefixes[0] != want.PathPrefixes[0] ||
		len(got.Conditions) != 1 || got.Conditions[0] != want.Conditions[0] ||
		len(got.Waivers) != 1 || got.Waivers[0] != want.Waivers[0] {
		t.Fatalf("scope = %+v, want %+v", got, want)
	}
	if read := s.Goals()[0]; read.CoverageScope == nil || read.CoverageScope.Waivers[0] != "cell:b" {
		t.Fatalf("stored scope not readable: %+v", read.CoverageScope)
	}

	if _, err := s.SetGoalCoverageScope(g.ID, &model.GoalCoverage{PathPrefixes: []string{"web 模块"}}); err == nil {
		t.Fatal("a non-address path prefix was accepted")
	}
	if read := s.Goals()[0].CoverageScope; read == nil || read.PathPrefixes[0] != "/web/" {
		t.Fatalf("failed write changed the stored scope: %+v", read)
	}

	if _, err := s.SetGoalCoverageScope(g.ID, &model.GoalCoverage{Hosts: []string{" ", ""}}); err != nil {
		t.Fatal(err)
	}
	if read := s.Goals()[0].CoverageScope; read != nil {
		t.Fatalf("empty scope was stored instead of cleared: %+v", read)
	}
	if _, err := s.SetGoalCoverageScope(g.ID, nil); err != nil {
		t.Fatal(err)
	}
	if read := s.Goals()[0].CoverageScope; read != nil {
		t.Fatalf("nil scope did not clear: %+v", read)
	}
	if _, err := s.SetGoalCoverageScope("g_missing", &model.GoalCoverage{Hosts: []string{"h"}}); err == nil {
		t.Fatal("unknown goal accepted a scope")
	}
}

func TestNormalizeCoverageManifestValidShapes(t *testing.T) {
	all := &model.CoverageManifest{
		Revision: 9,
		Mode:     " ALL ",
		Source:   " goal-document@v3 ",
		Members: []model.CoverageMember{
			{Key: " 10.0.0.5|endpoint|/b ", Label: " 接口 B "},
			{Key: "10.0.0.5|endpoint|/a"},
			{Key: "10.0.0.5|host|10.0.0.5", Condition: " auth=anonymous "},
			{Key: " 10.0.0.5|service|443 "},
			{Key: "   "},
		},
		Excluded: []model.CoverageExclusion{
			{Key: "10.0.0.5|endpoint|/b", Reason: " 操作员豁免 "},
		},
	}
	got, err := NormalizeCoverageManifest(all)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != 0 {
		t.Fatalf("normalized revision = %d, want 0 (server-owned)", got.Revision)
	}
	if got.Mode != model.CoverageModeAll || got.Source != "goal-document@v3" {
		t.Fatalf("mode/source = %q/%q", got.Mode, got.Source)
	}
	wantMembers := []string{"10.0.0.5|endpoint|/a", "10.0.0.5|endpoint|/b", "10.0.0.5|host|10.0.0.5", "10.0.0.5|service|443"}
	if len(got.Members) != len(wantMembers) {
		t.Fatalf("members = %+v, want keys %v", got.Members, wantMembers)
	}
	for i, key := range wantMembers {
		if got.Members[i].Key != key {
			t.Fatalf("members[%d].Key = %q, want %q (sorted)", i, got.Members[i].Key, key)
		}
	}
	if got.Members[0].Label != "" || got.Members[1].Label != "接口 B" || got.Members[2].Condition != "auth=anonymous" {
		t.Fatalf("member labels/conditions not trimmed: %+v", got.Members)
	}
	if len(got.Excluded) != 1 || got.Excluded[0].Key != "10.0.0.5|endpoint|/b" || got.Excluded[0].Reason != "操作员豁免" {
		t.Fatalf("excluded = %+v", got.Excluded)
	}

	any, err := NormalizeCoverageManifest(&model.CoverageManifest{Mode: "any", Source: "operator:goal#coverage"})
	if err != nil {
		t.Fatal(err)
	}
	if any.Mode != model.CoverageModeAny || any.Members != nil {
		t.Fatalf("any manifest = %+v, want no members", any)
	}
	blankAny, err := NormalizeCoverageManifest(&model.CoverageManifest{Mode: "any", Source: "s", Members: []model.CoverageMember{{Key: " "}}})
	if err != nil || blankAny.Members != nil {
		t.Fatalf("any with blank members = %+v, %v", blankAny, err)
	}
	if m, err := NormalizeCoverageManifest(nil); m != nil || err != nil {
		t.Fatalf("nil manifest = %+v, %v, want nil,nil", m, err)
	}
}

func TestNormalizeCoverageManifestRejects(t *testing.T) {
	base := func() *model.CoverageManifest {
		return &model.CoverageManifest{
			Mode: "all", Source: "goal-document@v3",
			Members: []model.CoverageMember{{Key: "10.0.0.5|endpoint|/a"}, {Key: "10.0.0.5|endpoint|/b"}},
		}
	}
	cases := []struct {
		name string
		next func(m *model.CoverageManifest) *model.CoverageManifest
	}{
		{"unknown mode", func(m *model.CoverageManifest) *model.CoverageManifest { m.Mode = "scope"; return m }},
		{"empty source", func(m *model.CoverageManifest) *model.CoverageManifest { m.Source = "  "; return m }},
		{"wrong key segments", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[0].Key = "10.0.0.5|endpoint"
			return m
		}},
		{"bad kind", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[0].Key = "10.0.0.5|path|/a"
			return m
		}},
		{"endpoint selector without slash", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[0].Key = "10.0.0.5|endpoint|a"
			return m
		}},
		{"prefix selector without slash", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[0].Key = "10.0.0.5|prefix|web"
			return m
		}},
		{"empty host segment", func(m *model.CoverageManifest) *model.CoverageManifest { m.Members[0].Key = "|endpoint|/a"; return m }},
		{"empty selector segment", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[0].Key = "10.0.0.5|endpoint| "
			return m
		}},
		{"duplicate member", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Members[1].Key = "10.0.0.5|endpoint|/a"
			return m
		}},
		{"exclusion outside members", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Excluded = []model.CoverageExclusion{{Key: "10.0.0.5|endpoint|/z", Reason: "不存在"}}
			return m
		}},
		{"duplicate exclusion", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Excluded = []model.CoverageExclusion{
				{Key: "10.0.0.5|endpoint|/a", Reason: "第一次"},
				{Key: "10.0.0.5|endpoint|/a", Reason: "第二次"},
			}
			return m
		}},
		{"exclusion without reason", func(m *model.CoverageManifest) *model.CoverageManifest {
			m.Excluded = []model.CoverageExclusion{{Key: "10.0.0.5|endpoint|/a", Reason: " "}}
			return m
		}},
		{"any with members", func(m *model.CoverageManifest) *model.CoverageManifest { m.Mode = "any"; return m }},
	}
	for _, tc := range cases {
		if _, err := NormalizeCoverageManifest(tc.next(base())); err == nil {
			t.Fatalf("%s: accepted an invalid manifest", tc.name)
		}
	}
	if _, err := NormalizeCoverageManifest(&model.CoverageManifest{Mode: "all", Source: "s"}); err == nil {
		t.Fatal("all without members accepted")
	}
}
