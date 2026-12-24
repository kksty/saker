package board

import (
	"strings"
	"testing"
)

func TestForPromptKeepsActiveDecisionFactsAndRedactsNotes(t *testing.T) {
	v := View{
		RecentFindings: []Item{
			{ID: "f_vuln", Kind: "vuln", Title: "结论", Summary: "证据确凿"},
			{ID: "f_svc", Kind: "service", Title: "T", Summary: "S"},
		},
		RecentNotes: []Item{
			{ID: "f_n", Kind: "note", Title: "N", Summary: "NS",
				Tags: []string{"result:denied", "product:demo"}},
		},
		Ports:    []PortGroup{{Port: "1234", Members: []string{"raw service title"}}},
		Coverage: []CoverageItem{{Host: "raw host title"}},
	}
	got := ForPrompt(v)
	if len(got.RecentFindings) != 2 || len(got.RecentNotes) != 1 {
		t.Fatalf("prompt facts = %d findings / %d notes, want 2/1", len(got.RecentFindings), len(got.RecentNotes))
	}
	if got.RecentFindings[0].Title != "结论" || got.RecentFindings[0].Summary != "证据确凿" {
		t.Fatalf("active conclusion lost its text: %+v", got.RecentFindings[0])
	}
	if got.RecentFindings[1].Title != "T" || got.RecentFindings[1].Summary != "S" {
		t.Fatalf("active observation hid its text: %+v", got.RecentFindings[1])
	}
	note := got.RecentNotes[0]
	if note.Title != "N" {
		t.Fatalf("note title was dropped from the decision context: %+v", note)
	}
	if strings.Contains(note.Summary, "NS") {
		t.Fatalf("note body leaked into the decision context: %q", note.Summary)
	}
	if len(note.Tags) != 1 || note.Tags[0] != "result:denied" {
		t.Fatalf("note polarity tags = %v, want only result:denied", note.Tags)
	}
	if len(got.Coverage) != 0 || len(got.Ports) != 0 {
		t.Fatal("prompt carries unfiltered fact aggregates")
	}
}
