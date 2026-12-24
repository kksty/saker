package decider

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestStopLineHoldsWorkOpenForUnwaivedBlindSpots(t *testing.T) {
	st := newStore(t)
	ev, err := st.AddEvidence(model.Evidence{URI: "fixture.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "support", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "cover /web anonymously"})
	if err != nil {
		t.Fatal(err)
	}
	receipt := &model.CoverageReceipt{
		TotalKnown: true,
		Total:      3,
		Covered:    1,
		Untested:   2,
		BlindSpots: []model.ReceiptItem{
			{Key: "10.0.0.5|endpoint|/web/b|auth=anonymous", Title: "10.0.0.5 /web/b auth=anonymous", Reason: "未测"},
			{Key: "10.0.0.5|endpoint|/web/b|auth=anonymous", Title: "10.0.0.5 /web/b auth=anonymous", Reason: "未测"},
			{Key: "10.0.0.5|endpoint|/web/c|auth=anonymous", Title: "10.0.0.5 /web/c auth=anonymous", Reason: "未测"},
		},
	}
	if _, err := st.PinGoalByRun(g.ID, ev.ID, "fixture complete", []string{f.ID}, "", receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{PathPrefixes: []string{"/web"}}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	if r.workFinished() {
		t.Fatal("workFinished ignored unwaived blind spots and may auto-pause before they are addressed")
	}
	if !r.needsAttention() {
		t.Fatal("an unwaived blind spot must require a decision round")
	}

	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		PathPrefixes: []string{"/web"},
		Waivers:      []string{"10.0.0.5|endpoint|/web/b|auth=anonymous"},
	}); err != nil {
		t.Fatal(err)
	}
	if r.workFinished() {
		t.Fatal("one remaining unwaived blind spot was ignored")
	}

	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		PathPrefixes: []string{"/web"},
		Waivers: []string{
			"10.0.0.5|endpoint|/web/b|auth=anonymous",
			"10.0.0.5|endpoint|/web/c|auth=anonymous",
		},
	}); err != nil {
		t.Fatal(err)
	}
	r = NewRunner(st, nil, "")
	if !r.workFinished() {
		t.Fatal("all blind spots waived but workFinished is still false")
	}
	if r.needsAttention() {
		t.Fatal("all blind spots waived but a decision round is still demanded")
	}
}

func TestWorkFinishedIgnoresBlindSpotsWithoutADeclaredScope(t *testing.T) {
	st := newStore(t)
	ev, err := st.AddEvidence(model.Evidence{URI: "fixture.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "support", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "legacy goal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoalByRun(g.ID, ev.ID, "fixture complete", []string{f.ID}, "", &model.CoverageReceipt{
		BlindSpots: []model.ReceiptItem{{Key: "cell:orphan", Reason: "未测"}},
	}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	if !r.workFinished() {
		t.Fatal("a met goal without CoverageScope changed behaviour")
	}
	if r.needsAttention() {
		t.Fatal("a met goal without CoverageScope demanded a round")
	}
}
