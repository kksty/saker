package model

import "testing"

func TestDispatchGenerationUsesMonotonicRunGeneration(t *testing.T) {
	in := Intent{ID: "in_1", Attempts: 1}
	runs := []Run{
		{ID: "r_1", IntentID: "in_1", Generation: 1},
		{ID: "r_2", IntentID: "in_1", Generation: 3},
		{ID: "r_x", IntentID: "in_2", Generation: 9},
	}
	if got := DispatchGeneration(in, runs); got != 3 {
		t.Fatalf("dispatch generation = %d, want 3", got)
	}
	if got := DispatchGeneration(Intent{ID: "in_old", Attempts: 2}, runs); got != 2 {
		t.Fatalf("attempts-only fallback = %d, want 2", got)
	}
	all := DispatchGenerations([]Intent{in, {ID: "in_2", Attempts: 1}, {ID: "in_old", Attempts: 2}}, runs)
	if all["in_1"] != 3 || all["in_2"] != 9 || all["in_old"] != 2 {
		t.Fatalf("dispatch generations = %+v", all)
	}
}
