package store

import (
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestExperiencePatternRequiresConnectedTypedRelationships(t *testing.T) {
	for _, p := range []*model.ExperiencePattern{
		{},
		{Nodes: []model.PatternNode{{Name: "a", Type: "fact"}, {Name: "b", Type: "fact"}}},
		{Nodes: []model.PatternNode{{Name: "a", Type: "fact"}, {Name: "b", Type: "fact"}}, Edges: []model.PatternEdge{{Source: "a", Target: "b", Kind: "premise"}}},
		{Nodes: []model.PatternNode{{Name: "a", Type: "intent", EntityVar: "target"}}},
		{Nodes: []model.PatternNode{{Name: "a", Type: "intent", Kind: " "}}},
		{Nodes: []model.PatternNode{{Name: "a", Type: "fact", Tags: []string{" "}}}},
		{
			Nodes: []model.PatternNode{{Name: "a", Type: "fact"}, {Name: "step", Type: "intent"}},
			Edges: []model.PatternEdge{
				{Source: "a", Target: "step", Kind: "premise"},
				{Source: "a", Target: "step", Kind: "premise"},
			},
		},
	} {
		if err := ValidatePattern(p); err == nil {
			t.Fatalf("invalid pattern accepted: %+v", p)
		}
	}
}

func TestExperienceSnapshotsAndWriterResultsOwnTheirProvenance(t *testing.T) {
	s := open(t)
	f, _ := s.AddFact(model.Fact{Title: "source"})
	input := model.Playbook{Title: "experience", Origin: model.PlaybookFromExecutor, FromFactIDs: []string{f.ID}, Pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{Name: "source", Type: "fact", Tags: []string{"observed"}}}}}
	input.FromFactVersions = map[string]uint64{f.ID: 1}
	p, _, err := s.UpsertPlaybook(input)
	if err != nil {
		t.Fatal(err)
	}
	poison := func(p model.Playbook) {
		p.Pattern.Nodes[0].Tags[0] = "changed"
		p.FromFactVersions[f.ID] = 999
	}
	poison(input)
	poison(p)
	poison(s.Snapshot().Playbooks[0])
	ignored, changed, err := s.UpsertPlaybook(model.Playbook{Title: p.Title, Origin: model.PlaybookFromCommander})
	if err != nil || changed {
		t.Fatal("commander rewrote confirmed experience", err)
	}
	poison(ignored)
	retired, err := s.RetirePlaybook(p.ID, p.UpdatedAt, "operator", "已过期")
	if err != nil {
		t.Fatal(err)
	}
	poison(retired)
	saved, _ := s.PlaybookByID(p.ID)
	if saved.Pattern.Nodes[0].Tags[0] != "observed" || saved.FromFactVersions[f.ID] != 1 {
		t.Fatal("caller changed stored provenance", saved)
	}
}

func TestExecutorRedeclarationDoesNotRestoreArchivedExperience(t *testing.T) {
	s := open(t)
	p, _, _ := s.UpsertPlaybook(model.Playbook{Title: "experience", Origin: model.PlaybookFromExecutor, Doc: "first"})
	_, err := s.ArchivePlaybook(p.ID, p.UpdatedAt, true, "operator")
	if err != nil {
		t.Fatal(err)
	}
	updated, changed, err := s.UpsertPlaybook(model.Playbook{Title: p.Title, Origin: model.PlaybookFromExecutor, Doc: "second", SourceRunID: "latest"})
	if err != nil || !changed || !updated.Archived || updated.Doc != "second" || updated.SourceRunID != "latest" {
		t.Fatalf("redeclaration changed curation or lost content: %+v, %v", updated, err)
	}
}

func TestPlaybookPatternNormalizesKindEntityAndTags(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "pattern normalized", When: "条件", Origin: model.PlaybookFromCommander,
		Pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{
			Name: "source", Type: "fact", Kind: " VULN ", EntityVar: " target ",
			Tags: []string{" Observed ", "observed"},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	node := p.Pattern.Nodes[0]
	if node.Kind != "vuln" || node.EntityVar != "target" || !reflect.DeepEqual(node.Tags, []string{"Observed"}) {
		t.Fatalf("stored pattern not normalized: %+v", node)
	}
}

func TestChangingMatcherMetadataInvalidatesOldConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		pattern  *model.ExperiencePattern
		required []string
		change   func(*model.Playbook)
	}{
		{
			name:    "pattern",
			pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{Name: "a", Type: "fact", Tags: []string{"before"}}}},
			change: func(p *model.Playbook) {
				p.Pattern = &model.ExperiencePattern{Nodes: []model.PatternNode{{Name: "a", Type: "fact", Tags: []string{"after"}}}}
			},
		},
		{
			name:     "required_tags",
			required: []string{"before"},
			change:   func(p *model.Playbook) { p.RequiredTags = []string{"after"} },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := open(t)
			src := mustVerifiedSource(t, s, "来源事实")
			p, _, err := s.UpsertPlaybook(model.Playbook{
				Title: "matcher", When: "条件", Doc: "步骤",
				Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
				Pattern: tc.pattern, RequiredTags: tc.required,
			})
			if err != nil {
				t.Fatal(err)
			}
			facts := model.FactIndex(s.Snapshot().Facts)
			if !p.Confirmed(facts) || len(p.Confirmations) != 1 || p.ContentVersion != 0 {
				t.Fatalf("fixture not freshly confirmed: %+v", p)
			}

			tags := []string{" Redis ", "redis", "X"}
			edited, err := s.EditPlaybook(p.ID, p.UpdatedAt, "pt_in_1", PlaybookEdit{Tags: &tags})
			if err != nil {
				t.Fatal(err)
			}
			if edited.ContentVersion != 0 || len(edited.Confirmations) != 1 || edited.Status != model.PlaybookConfirmed || !edited.Confirmed(facts) {
				t.Fatalf("tag-only edit invalidated confirmation: %+v", edited)
			}

			changed := model.Playbook{ID: p.ID, Title: p.Title, When: p.When, Doc: p.Doc, Origin: model.PlaybookFromExecutor}
			tc.change(&changed)
			updated, _, err := s.UpsertPlaybook(changed)
			if err != nil {
				t.Fatal(err)
			}
			if updated.ContentVersion != 1 || updated.Status != model.PlaybookCandidate || len(updated.Confirmations) != 1 || updated.Confirmed(facts) || updated.ContentProblem() == "" {
				t.Fatalf("matcher change did not invalidate the old confirmation: %+v", updated)
			}

			changed.FromFactIDs = []string{src.ID}
			changed.SourceRunID = "run_1"
			reconfirmed, _, err := s.UpsertPlaybook(changed)
			if err != nil {
				t.Fatal(err)
			}
			if reconfirmed.ContentVersion != 1 || reconfirmed.Status != model.PlaybookConfirmed || len(reconfirmed.Confirmations) != 2 || !reconfirmed.Confirmed(facts) {
				t.Fatalf("matcher change was not reconfirmable with a new receipt: %+v", reconfirmed)
			}
			if old, last := reconfirmed.Confirmations[0], reconfirmed.Confirmations[1]; old.ContentVersion != 0 || last.ContentVersion != 1 || last.ContentHash != reconfirmed.ContentDigest() {
				t.Fatalf("receipts do not bind the matcher content versions: old=%+v last=%+v", old, last)
			}
		})
	}
}
