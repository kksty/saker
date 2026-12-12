package store

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC)
}

func end(t time.Time) *time.Time { return &t }

func runRow(id, intent string, start time.Time, finish *time.Time) model.Run {
	return model.Run{ID: id, IntentID: intent, StartedAt: start, EndedAt: finish}
}

func factAt(id string, createdAt time.Time, observed *time.Time, sourceRun string) model.Fact {
	return model.Fact{ID: id, IntentID: "in_a", SourceRunID: sourceRun, CreatedAt: createdAt, ObservedAt: observed}
}

// The window is [from, to] around the declaring run's start and the fact's own
// time; other directions count when their run overlaps that window. The
// boundaries are the acceptance's: a run that ends exactly when the window
// starts is over, and one that starts after the window closes has not begun.
func TestDeriveConcurrentIntents(t *testing.T) {
	source := runRow("a1", "in_a", at(10, 0), end(at(11, 0)))
	db := DB{
		Runs: []model.Run{
			source,
			runRow("b1", "in_b", at(10, 20), end(at(10, 40))),
			runRow("c1", "in_c", at(9, 0), end(at(10, 0))),
			runRow("d1", "in_d", at(10, 31), end(at(10, 50))),
			runRow("e1", "in_e", at(10, 25), nil),
			runRow("a0", "in_a", at(8, 0), end(at(9, 0))),
		},
		Intents: []model.Intent{
			{ID: "in_a", Title: "甲"}, {ID: "in_b", Title: "乙"}, {ID: "in_c", Title: "丙"},
			{ID: "in_d", Title: "丁"}, {ID: "in_e", Title: "戊"},
		},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got == nil {
		t.Fatal("window was not derived")
	}
	if !got.WindowFrom.Equal(at(10, 0)) || !got.WindowTo.Equal(at(10, 30)) {
		t.Fatalf("window = [%s, %s], want [10:00, 10:30]", got.WindowFrom, got.WindowTo)
	}
	var ids []string
	for _, c := range got.Intents {
		ids = append(ids, c.IntentID)
	}
	// Ordered by the overlapping run's start: B 10:20, E 10:25. C ended exactly
	// when the window opened, D started after it closed, and A's earlier run is
	// the same direction.
	if len(ids) != 2 || ids[0] != "in_b" || ids[1] != "in_e" {
		t.Fatalf("intents = %v, want [in_b in_e] ordered by start", ids)
	}
}

// The same fixture exercises D and the run that ended before the window; both
// must stay out.
func TestDeriveConcurrentIntentsExcludesOutsideTheWindow(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("d1", "in_d", at(10, 31), end(at(10, 50))),
			runRow("c1", "in_c", at(9, 0), end(at(10, 0))),
		},
		Intents: []model.Intent{{ID: "in_d", Title: "丁"}, {ID: "in_c", Title: "丙"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 0 || len(got.Intents) != 0 {
		t.Fatalf("intents = %+v total=%d, want none", got.Intents, got.Total)
	}
}

// The fact may carry its own observation time; the window then centers on it.
func TestDeriveConcurrentIntentsUsesObservedAt(t *testing.T) {
	observed := at(9, 50)
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("f1", "in_f", at(9, 40), end(at(9, 55))),
		},
		Intents: []model.Intent{{ID: "in_f", Title: "己"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), &observed, "a1"))
	if !got.WindowFrom.Equal(at(9, 50)) || !got.WindowTo.Equal(at(10, 0)) {
		t.Fatalf("window = [%s, %s], want [09:50, 10:00]", got.WindowFrom, got.WindowTo)
	}
	if got.Total != 1 || got.Intents[0].IntentID != "in_f" {
		t.Fatalf("intents = %+v, want in_f", got.Intents)
	}
}

// A fact recorded after its run ended does not reach back over the run's tail.
func TestDeriveConcurrentIntentsClipsToTheRunEnd(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("g1", "in_g", at(11, 5), end(at(11, 20))),
		},
		Intents: []model.Intent{{ID: "in_g", Title: "庚"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(11, 10), nil, "a1"))
	if !got.WindowTo.Equal(at(11, 0)) {
		t.Fatalf("window_to = %s, want the run end 11:00", got.WindowTo)
	}
	if got.Total != 0 {
		t.Fatalf("intents = %+v, want none after the run ended", got.Intents)
	}
}

// Without a declaring run the answer is "cannot tell" (nil), not an empty list.
func TestDeriveConcurrentIntentsNeedsADeclaringRun(t *testing.T) {
	db := DB{
		Runs:    []model.Run{runRow("b1", "in_b", at(10, 20), end(at(10, 40)))},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	if got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "")); got != nil {
		t.Fatalf("no declaring run derived %+v, want nil", got)
	}
	// An unknown run id is the same answer.
	if got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "r_missing")); got != nil {
		t.Fatalf("unknown declaring run derived %+v, want nil", got)
	}
}

// Invocation.RunID is the fallback when SourceRunID is empty.
func TestDeriveConcurrentIntentsFallsBackToTheInvocation(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("b1", "in_b", at(10, 20), end(at(10, 40))),
		},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	f := factAt("f", at(10, 30), nil, "")
	f.Invocation = &model.DeclarationInvocation{RunID: "a1"}
	got := DeriveConcurrentIntents(db, f)
	if got == nil || got.Total != 1 || got.Intents[0].IntentID != "in_b" {
		t.Fatalf("derived = %+v, want in_b via Invocation.RunID", got)
	}
}

// Six listed, the real count kept, ordered by the overlapping run's start and
// then by intent id.
func TestDeriveConcurrentIntentsCapsTheListAtSix(t *testing.T) {
	runs := []model.Run{runRow("a1", "in_a", at(10, 0), end(at(11, 0)))}
	intents := []model.Intent{{ID: "in_a", Title: "甲"}}
	for i := 0; i < 8; i++ {
		id := "in_" + string(rune('b'+i))
		intents = append(intents, model.Intent{ID: id, Title: id})
		runs = append(runs, runRow("r"+id, id, at(10, 5+i), nil))
	}
	got := DeriveConcurrentIntents(DB{Runs: runs, Intents: intents}, factAt("f", at(10, 30), nil, "a1"))
	if len(got.Intents) != 6 || got.Total != 8 {
		t.Fatalf("listed=%d total=%d, want 6/8", len(got.Intents), got.Total)
	}
	for i := 1; i < len(got.Intents); i++ {
		if got.Intents[i].StartedAt.Before(got.Intents[i-1].StartedAt) {
			t.Fatalf("order broke at %d: %+v", i, got.Intents)
		}
	}
}

// Only a direction's own action counts: commander rounds, report drafts,
// embeddings and rows without an intent id are tooling, not actions on target.
func TestDeriveConcurrentIntentsIgnoresSupportRuns(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			{ID: "cmd", Purpose: "commander", StartedAt: at(10, 0), EndedAt: end(at(10, 40))},
			{ID: "rep", Purpose: "report", StartedAt: at(10, 10), EndedAt: end(at(10, 20))},
			{ID: "emb", Purpose: "embedding", StartedAt: at(10, 30), EndedAt: end(at(10, 31))},
			{ID: "bare", StartedAt: at(10, 5), EndedAt: end(at(10, 6))},
		},
		Intents: []model.Intent{{ID: "in_a", Title: "甲"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 0 || len(got.Intents) != 0 {
		t.Fatalf("support runs were counted: %+v", got.Intents)
	}
}

// A dynamic verifier run replays the target, so it is the direction's action.
func TestDeriveConcurrentIntentsCountsAVerifierRun(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			{ID: "v1", IntentID: "in_b", Purpose: "verifier", StartedAt: at(10, 20), EndedAt: end(at(10, 40))},
		},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 1 || got.Intents[0].IntentID != "in_b" {
		t.Fatalf("verifier run not counted: %+v", got.Intents)
	}
}

// A run that started before the window and never ended was still running.
func TestDeriveConcurrentIntentsCountsALongRunningNeighbour(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("b1", "in_b", at(8, 0), nil),
		},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 1 || got.Intents[0].IntentID != "in_b" {
		t.Fatalf("long-running neighbour not counted: %+v", got.Intents)
	}
}

// The declaring run is excluded by identity, not only by intent: a damaged
// ledger row carrying the same run id under another intent adds nothing.
func TestDeriveConcurrentIntentsSkipsTheSourceRun(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			runRow("a1", "in_b", at(10, 10), nil),
		},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 0 {
		t.Fatalf("the declaring run id was counted as a neighbour: %+v", got.Intents)
	}
}

// A zero StartedAt is a damaged row, not an instant.
func TestDeriveConcurrentIntentsSkipsAZeroStart(t *testing.T) {
	db := DB{
		Runs: []model.Run{
			runRow("a1", "in_a", at(10, 0), end(at(11, 0))),
			{ID: "broken", IntentID: "in_b"},
		},
		Intents: []model.Intent{{ID: "in_b", Title: "乙"}},
	}
	got := DeriveConcurrentIntents(db, factAt("f", at(10, 30), nil, "a1"))
	if got.Total != 0 {
		t.Fatalf("a zero-start run was counted: %+v", got.Intents)
	}
}
