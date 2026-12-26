package project

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func addCompletedGoal(t *testing.T, p *Project) {
	t.Helper()
	e, err := p.Store.AddEvidence(model.Evidence{URI: "in_fixture/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "依据", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	g, err := p.Store.AddGoal(model.Goal{Statement: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.PinGoal(g.ID, e.ID, "done", []string{f.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenKeepsExplicitPauseWhenAllGoalsMet(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
	}{
		{"manual", PauseKindManualPause},
		{"commander", PauseKindCommanderStandby},
		{"not started", PauseKindNotStarted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			m, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			p, err := m.Create("paused", "")
			if err != nil {
				t.Fatal(err)
			}
			addCompletedGoal(t, p)
			if err := p.SetPausedWithKind(true, tc.kind); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Get(p.ID); !got.IsPaused() || got.PauseKindOf() != tc.kind {
				t.Fatalf("reopen cleared %s pause: paused=%v kind=%q", tc.name, got.IsPaused(), got.PauseKindOf())
			}
		})
	}
}
