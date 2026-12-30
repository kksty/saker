package board

import (
	"testing"
)

func TestPromptDeltaOmitsUnchangedGoalsIntentsAndRunningRows(t *testing.T) {
	view := View{
		Goals:        GoalStats{Open: []GoalItem{{ID: "g1", Statement: "goal"}}, NeedsReview: []GoalItem{{ID: "g2", Statement: "review"}}, Total: 2},
		Open:         []Item{{ID: "in1", Title: "open", Status: "pending"}},
		Stopped:      []Item{{ID: "in2", Title: "stopped", Status: "pending"}},
		Waiting:      []Item{{ID: "in3", Title: "waiting", Status: "waiting"}},
		Running:      []Item{{ID: "in4", Title: "running", Status: "running", Pulse: &RunPulse{Run: "r1", IdleSeconds: 12, Events: 3}}},
		Frontier:     []FrontierItem{{ID: "in1", Title: "open", Ready: true}},
		RunAttention: []RunAttention{{Run: "r1", IntentID: "in4", Reasons: []string{"acceptance_stale"}}},
		Intents:      Counts{Total: 4, Pending: 1, Waiting: 1, Running: 1, Stopped: 1},
	}
	_, baseline := ApplyPromptDelta(view, nil)
	unchanged, next := ApplyPromptDelta(view, baseline)
	if unchanged.PromptDelta == nil || unchanged.PromptDelta.Omitted["goals.open"] != 1 || unchanged.PromptDelta.Omitted["open_intents"] != 1 || unchanged.PromptDelta.Omitted["running_intents"] != 1 {
		t.Fatalf("omitted = %+v", unchanged.PromptDelta)
	}
	if len(unchanged.Goals.Open)+len(unchanged.Open)+len(unchanged.Stopped)+len(unchanged.Waiting)+len(unchanged.Running)+len(unchanged.Frontier) != 0 {
		t.Fatalf("unchanged rows were repeated: %+v", unchanged)
	}
	if len(unchanged.RunAttention) != 1 || unchanged.Intents.Running != 1 {
		t.Fatalf("safety signals were trimmed: %+v", unchanged)
	}
	if len(next) != len(baseline) {
		t.Fatalf("baseline drifted: %d -> %d", len(baseline), len(next))
	}
}

func TestPromptDeltaReportsChangedAndRemovedRowsButKeepsCounts(t *testing.T) {
	before := View{
		Goals:   GoalStats{Open: []GoalItem{{ID: "g1", Statement: "goal"}}, Total: 1},
		Open:    []Item{{ID: "in1", Title: "one"}, {ID: "in2", Title: "two"}},
		Intents: Counts{Pending: 1},
	}
	_, baseline := ApplyPromptDelta(before, nil)
	after := View{
		Goals:   GoalStats{Open: []GoalItem{{ID: "g1", Statement: "goal changed"}}, Total: 1},
		Open:    []Item{{ID: "in1", Title: "one"}, {ID: "in3", Title: "three"}},
		Intents: Counts{Pending: 2},
	}
	got, _ := ApplyPromptDelta(after, baseline)
	if got.PromptDelta == nil || got.PromptDelta.Omitted["open_intents"] != 1 {
		t.Fatalf("delta = %+v", got.PromptDelta)
	}
	if len(got.Goals.Open) != 1 || got.Goals.Open[0].Statement != "goal changed" {
		t.Fatalf("changed goal was hidden: %+v", got.Goals.Open)
	}
	if len(got.Open) != 1 || got.Open[0].ID != "in3" {
		t.Fatalf("changed/added intents = %+v", got.Open)
	}
	removed := got.PromptDelta.Removed["open_intents"]
	if len(removed) != 1 || removed[0] != "in2" {
		t.Fatalf("removed intents = %v", removed)
	}
	if got.Intents.Pending != 2 {
		t.Fatalf("counts must stay full: %+v", got.Intents)
	}
}

func TestPromptDeltaKeepsCurrentIdleWhenOnlyRunningIdleChanges(t *testing.T) {
	first := View{Running: []Item{{ID: "in1", Title: "running", Pulse: &RunPulse{Run: "r1", IdleSeconds: 5, Events: 2}}}}
	_, baseline := ApplyPromptDelta(first, nil)
	second := View{Running: []Item{{ID: "in1", Title: "running", Pulse: &RunPulse{Run: "r1", IdleSeconds: 45, Events: 2}}}}
	got, _ := ApplyPromptDelta(second, baseline)
	if len(got.Running) != 0 || got.PromptDelta == nil || got.PromptDelta.Omitted["running_intents"] != 1 {
		t.Fatalf("idle-only change must not resend the row: %+v", got)
	}
	if got.PromptDelta.RunningIdle["r1"] != 45 {
		t.Fatalf("current idle = %+v, want 45", got.PromptDelta.RunningIdle)
	}
}

func TestPromptDeltaOmitsUnchangedDoneTitlesAndReportsReopenedOnes(t *testing.T) {
	first := View{Done: []string{"已完成的意图", "同名的意图", "同名的意图"}}
	_, baseline := ApplyPromptDelta(first, nil)
	second := View{Done: []string{"已完成的意图", "同名的意图", "同名的意图", "新完成的意图"}}
	got, next := ApplyPromptDelta(second, baseline)
	if got.PromptDelta == nil || got.PromptDelta.Omitted["done_intents"] != 3 {
		t.Fatalf("done omitted = %+v", got.PromptDelta)
	}
	if len(got.Done) != 1 || got.Done[0] != "新完成的意图" {
		t.Fatalf("done rows = %v, want only the new title", got.Done)
	}
	third := View{Done: []string{"已完成的意图"}}
	reopened, _ := ApplyPromptDelta(third, next)
	if len(reopened.Done) != 0 || reopened.PromptDelta == nil || reopened.PromptDelta.Omitted["done_intents"] != 1 {
		t.Fatalf("unchanged done title = %v delta=%+v", reopened.Done, reopened.PromptDelta)
	}
	if removed := reopened.PromptDelta.Removed["done_intents"]; len(removed) != 2 || removed[0] != "同名的意图" || removed[1] != "新完成的意图" {
		t.Fatalf("removed done titles = %v", removed)
	}
}

func TestPromptDeltaDoesNotReportStillPresentDoneTitleAsRemoved(t *testing.T) {
	first := View{Done: []string{"A", "A"}}
	_, baseline := ApplyPromptDelta(first, nil)
	second := View{Done: []string{"A"}}
	got, _ := ApplyPromptDelta(second, baseline)
	if got.PromptDelta == nil || got.PromptDelta.Omitted["done_intents"] != 1 {
		t.Fatalf("delta = %+v", got.PromptDelta)
	}
	if len(got.Done) != 0 {
		t.Fatalf("still-present duplicate title was repeated: %v", got.Done)
	}
	if removed := got.PromptDelta.Removed["done_intents"]; len(removed) != 0 {
		t.Fatalf("still-present title reported as removed: %v", removed)
	}

	onlyA := View{Done: []string{"A"}}
	_, prev := ApplyPromptDelta(onlyA, nil)
	gone, _ := ApplyPromptDelta(View{}, prev)
	if removed := gone.PromptDelta.Removed["done_intents"]; len(removed) != 1 || removed[0] != "A" {
		t.Fatalf("gone title removed = %v, want [A]", removed)
	}
}

func TestPromptDeltaDoesNotOverwriteCallerBackingSlices(t *testing.T) {
	backing := []Item{{ID: "in1", Title: "one"}, {ID: "in2", Title: "two"}, {ID: "in3", Title: "three"}}
	view := View{Open: backing[:2]}
	_, baseline := ApplyPromptDelta(view, nil)
	second := View{Open: backing[:3]}
	got, _ := ApplyPromptDelta(second, baseline)
	if len(got.Open) != 1 || got.Open[0].ID != "in3" {
		t.Fatalf("changed rows = %+v, want only in3", got.Open)
	}
	if backing[0].ID != "in1" || backing[1].ID != "in2" {
		t.Fatalf("caller view was mutated through shared backing array: %+v", backing[:2])
	}

	done := make([]string, 2, 4)
	done[0], done[1] = "A", "B"
	_, doneBaseline := ApplyPromptDelta(View{Done: []string{"A", "B"}}, nil)
	gotDone, _ := ApplyPromptDelta(View{Done: append(done, "C")}, doneBaseline)
	if len(gotDone.Done) != 1 || gotDone.Done[0] != "C" {
		t.Fatalf("new done rows = %v, want [C]", gotDone.Done)
	}
	if done[0] != "A" || done[1] != "B" {
		t.Fatalf("caller done slice was mutated through shared backing array: %v", done[:2])
	}
}
