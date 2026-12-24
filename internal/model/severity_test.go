package model

import "testing"

func TestNormalizeSeverityKeepsOnlyTheFourGrades(t *testing.T) {
	cases := map[string]string{
		"critical": SeverityCritical,
		" HIGH ":   SeverityHigh,
		"Medium":   SeverityMedium,
		"low":      SeverityLow,
		"info":     "",
		"unknown":  "",
		"severe":   "",
		"":         "",
	}
	for in, want := range cases {
		if got := NormalizeSeverity(in); got != want {
			t.Fatalf("NormalizeSeverity(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSeverityRankOrdersUngradedLast(t *testing.T) {
	order := []string{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, ""}
	for i := 1; i < len(order); i++ {
		if SeverityRank(order[i-1]) <= SeverityRank(order[i]) {
			t.Fatalf("rank(%q) must be greater than rank(%q)", order[i-1], order[i])
		}
	}
	if SeverityRank("severe") != 0 {
		t.Fatal("an unknown value must rank as ungraded, not as a tier")
	}
}
