package main

import "testing"

func TestModelContextUnknownIsZeroNotAGuess(t *testing.T) {
	h := &hub{}
	if got := h.modelContext(); got != 0 {
		t.Fatalf("modelContext without settings = %d, want 0 (unknown)", got)
	}
}
