package retrieval

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestExperienceRecallsDeadEndButNotArchivedOrRetired(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	active, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same active dead end", When: "条件", Doc: "步骤", Outcome: model.PlaybookDeadEnd,
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	archived, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same archived dead end", When: "条件", Outcome: model.PlaybookDeadEnd,
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchivePlaybook(archived.ID, archived.UpdatedAt, true, "operator"); err != nil {
		t.Fatal(err)
	}
	retired, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same retired dead end", When: "条件", Outcome: model.PlaybookDeadEnd,
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetirePlaybook(retired.ID, retired.UpdatedAt, "operator", "fixture"); err != nil {
		t.Fatal(err)
	}

	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	if len(rows) != 1 || rows[0].Playbook.ID != active.ID {
		t.Fatalf("recalled = %+v, want only active dead end %s", rows, active.ID)
	}
	if rows[0].Playbook.Outcome != model.PlaybookDeadEnd {
		t.Fatalf("recall lost dead_end outcome: %+v", rows[0].Playbook)
	}
}

func TestConfirmedPlaybookOutranksEqualCandidate(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	candidate, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same candidate", When: "条件", Doc: "步骤",
		Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
		FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same confirmed", When: "条件", Doc: "步骤",
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	if len(rows) != 2 {
		t.Fatalf("recalled = %+v, want two entries", rows)
	}
	if rows[0].Playbook.ID != confirmed.ID || rows[0].Score != 3 {
		t.Fatalf("confirmed row = %+v, want score 3 (1 lexical + 2 confirmed) first", rows[0])
	}
	if rows[1].Playbook.ID != candidate.ID || rows[1].Score != 1 {
		t.Fatalf("candidate row = %+v, want score 1 (lexical only)", rows[1])
	}

	if _, err := s.WithdrawFact(src.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}
	rows = ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	wantFirst := candidate.ID
	if confirmed.ID < wantFirst {
		wantFirst = confirmed.ID
	}
	if len(rows) != 2 || rows[0].Playbook.ID != wantFirst {
		t.Fatalf("withdrawn confirmation still led: %+v", rows)
	}
	for _, row := range rows {
		if row.Score != 1 {
			t.Fatalf("withdrawn source kept confirmation weight: %+v", row)
		}
		if row.Playbook.ID == confirmed.ID && (row.Playbook.Status != model.PlaybookCandidate || !row.Playbook.SourceChanged) {
			t.Fatalf("withdrawn source did not downgrade the read-side row: %+v", row.Playbook)
		}
	}
}

func TestConfirmationWeightDoesNotCountReceipts(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same receipts", When: "条件", Doc: "步骤",
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, _, err := s.UpsertPlaybook(model.Playbook{
		ID: p.ID, Title: p.Title, When: p.When, Doc: p.Doc,
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID}, SourceRunID: "run_extra",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Confirmations) != 2 {
		t.Fatalf("fixture did not append a historical receipt: %+v", updated.Confirmations)
	}
	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	if len(rows) != 1 || rows[0].Score != 3 {
		t.Fatalf("receipt count changed the weight: %+v", rows)
	}
}

func TestConfirmedPlaybookDoesNotBypassQueryOrMissingConditions(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "alpha", When: "条件", Doc: "步骤",
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
		RequiredTags: []string{"missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "unrelated"}); len(rows) != 0 {
		t.Fatalf("confirmed entry bypassed a non-matching query: %+v", rows)
	}
	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "alpha"})
	if len(rows) != 1 {
		t.Fatalf("recalled = %+v, want the matching row", rows)
	}
	if rows[0].Score != 3 || rows[0].Match != "missing" || len(rows[0].MissingTags) != 1 {
		t.Fatalf("confirmation changed condition matching: %+v", rows[0])
	}
	if rows[0].Playbook.ID != p.ID {
		t.Fatalf("wrong row: %+v", rows[0].Playbook)
	}
}

func TestRequiredTagsNeedAllConditionsForFixedScore(t *testing.T) {
	s := ledger(t)
	if _, err := s.AddFact(model.Fact{Title: "tags", Tags: []string{" Auth ", "One", "TWO", "three"}}); err != nil {
		t.Fatal(err)
	}
	all, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same all", When: "条件", Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
		RequiredTags: []string{"auth", "one", "two", "three"},
	})
	if err != nil {
		t.Fatal(err)
	}
	partial, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same partial", When: "条件", Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
		RequiredTags: []string{"auth", "missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	byID := map[string]Experience{}
	for _, row := range rows {
		byID[row.Playbook.ID] = row
	}
	if got := byID[all.ID]; got.Score != 3 || got.Match != "matched" || len(got.MissingTags) != 0 {
		t.Fatalf("all conditions = %+v, want lexical 1 + fixed condition 2", got)
	}
	if got := byID[partial.ID]; got.Score != 1 || got.Match != "missing" || len(got.MissingTags) != 1 {
		t.Fatalf("partial conditions = %+v, want lexical only and missing", got)
	}
}

func TestExperienceMatchedPatternKeepsBindingsWhenRequiredTagMissing(t *testing.T) {
	s := ledger(t)
	f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "before", Tags: []string{" Observed "}, EntityRef: "host:1"})
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "pattern missing tag", When: "条件", Doc: "步骤",
		Origin: model.PlaybookFromExecutor, RequiredTags: []string{"missing"},
		Pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{
			Name: "source", Type: "fact", Kind: " VULN ", Tags: []string{"observed"}, EntityVar: "target",
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "pattern"})
	if len(rows) != 1 || rows[0].Playbook.ID != p.ID {
		t.Fatalf("recalled = %+v, want one pattern row", rows)
	}
	row := rows[0]
	if row.Match != "missing" || row.Structure.State != "matched" || len(row.MissingTags) != 1 {
		t.Fatalf("aggregate state = match %q structure %+v missing %v", row.Match, row.Structure, row.MissingTags)
	}
	if got := row.Structure.Bindings["source"]; got != "fact:"+f.ID {
		t.Fatalf("binding = %q, want fact:%s", got, f.ID)
	}
	if len(row.SupportingFacts) != 1 || row.SupportingFacts[0] != f.ID {
		t.Fatalf("supporting facts = %v, want the pattern-bound fact", row.SupportingFacts)
	}
	if row.Score != 1 {
		t.Fatalf("score = %d, want lexical 1 without a pattern bonus while a required tag is missing", row.Score)
	}
}

func TestPatternScoreIsFixedNotScaledByShape(t *testing.T) {
	s := ledger(t)
	before, err := s.AddFact(model.Fact{Kind: "vuln", Title: "before", Tags: []string{"before"}, EntityRef: "host:1"})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.CreateIntent(model.Intent{Title: "step", FromFactIDs: []string{before.ID}})
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.AddFact(model.Fact{Kind: "vuln", Title: "after", Tags: []string{"after"}, EntityRef: "host:1", IntentID: step.ID})
	if err != nil {
		t.Fatal(err)
	}
	small, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same small", When: "条件", Doc: "步骤", Origin: model.PlaybookFromExecutor,
		Pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{Name: "a", Type: "fact", Tags: []string{"before"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	big, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "same big", When: "条件", Doc: "步骤", Origin: model.PlaybookFromExecutor,
		Pattern: &model.ExperiencePattern{
			Nodes: []model.PatternNode{
				{Name: "a", Type: "fact", Tags: []string{"before"}},
				{Name: "step", Type: "intent"},
				{Name: "b", Type: "fact", Tags: []string{"after"}},
			},
			Edges: []model.PatternEdge{
				{Source: "a", Target: "step", Kind: "premise"},
				{Source: "step", Target: "b", Kind: "produces"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := ExperienceCandidates(s.Snapshot(), ExperienceQuery{Q: "same"})
	byID := map[string]Experience{}
	for _, row := range rows {
		byID[row.Playbook.ID] = row
	}
	if got := byID[small.ID]; got.Score != 3 || got.Match != "matched" {
		t.Fatalf("small pattern = %+v, want lexical 1 + fixed pattern 2", got)
	}
	if got := byID[big.ID]; got.Score != 3 || got.Match != "matched" {
		t.Fatalf("big pattern = %+v, want the same fixed bonus, got lexical 1 + fixed 2", got)
	}
	supported := map[string]bool{}
	for _, id := range byID[big.ID].SupportingFacts {
		supported[id] = true
	}
	if got := byID[big.ID]; len(got.Structure.Bindings) != 3 || !supported[before.ID] || !supported[after.ID] {
		t.Fatalf("big pattern lost bindings/supporting facts: %+v", got)
	}
}
