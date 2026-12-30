package model

import "testing"

func TestMaterialKindVocabularyKeepsFindingsAndReviewQueueNarrow(t *testing.T) {
	for _, kind := range []string{"source", "artifact", "host", "service", "loot", "access"} {
		if !ReviewableKind(kind) {
			t.Fatalf("%s should be reviewable material for goal acceptance", kind)
		}
		if ReportFindingKind(kind) || IndependentReviewKind(kind) {
			t.Fatalf("%s must not become a finding or enter the independent review queue", kind)
		}
	}
	for _, kind := range []string{"vuln", "cred"} {
		if !ReviewableKind(kind) || !ReportFindingKind(kind) || !IndependentReviewKind(kind) {
			t.Fatalf("%s should be an acceptance basis, a report finding and review-eligible", kind)
		}
	}
	for _, kind := range []string{"note", ""} {
		if ReviewableKind(kind) || ReportFindingKind(kind) || IndependentReviewKind(kind) {
			t.Fatalf("%q is a clue, not a conclusion", kind)
		}
	}
}
