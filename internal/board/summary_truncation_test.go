package board

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// SummaryTruncated means "this display path cut the summary", not "the text
// ends with an ellipsis". The boundary is: 240 runes fit (including one whose
// own author ended it with "…"), 241 runes are cut. Marking the first cases
// would make a complete text look clipped; missing the last would hide the cut.
// The prompt board and the session face must agree, ForPrompt must not re-clip
// a finding that decisionFacts already clipped, and a clue's fixed replacement
// sentence is not a clipped summary.
func TestPromptSummaryTruncationFlagBoundary(t *testing.T) {
	short := "仅适用于第一版…"
	atLimit := strings.Repeat("文", PromptSummaryRunes)
	limitWithEllipsis := strings.Repeat("文", PromptSummaryRunes-1) + "…"
	over := strings.Repeat("文", PromptSummaryRunes+1)
	clipped := strings.Repeat("文", PromptSummaryRunes) + "…"
	cases := []struct {
		name        string
		summary     string
		wantFlag    bool
		wantSummary string
	}{
		{"normal-empty", "", false, ""},
		{"short-with-authored-ellipsis", short, false, short},
		{"exactly-at-limit", atLimit, false, atLimit},
		{"at-limit-authored-ellipsis", limitWithEllipsis, false, limitWithEllipsis},
		{"one-over-limit", over, true, clipped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := View{
				Open:           []Item{{ID: "in_1", Summary: tc.summary}},
				Stopped:        []Item{{ID: "in_2", Summary: tc.summary}},
				Waiting:        []Item{{ID: "in_3", Summary: tc.summary}},
				RecentFindings: []Item{{ID: "f_1", Kind: "vuln", Summary: tc.summary}},
				RecentNotes:    []Item{{ID: "f_2", Kind: "note", Summary: tc.summary}},
			}
			got := ForPrompt(v)
			promptRows := []Item{
				got.Open[0], got.Stopped[0], got.Waiting[0], got.RecentFindings[0],
			}
			for i, row := range promptRows {
				if row.Summary != tc.wantSummary || row.SummaryTruncated != tc.wantFlag {
					t.Fatalf("prompt row %d summary=%q truncated=%v, want %q/%v",
						i, row.Summary, row.SummaryTruncated, tc.wantSummary, tc.wantFlag)
				}
			}
			// The clue body is replaced by a fixed sentence, so its flag must be
			// false regardless of how long the stored body was.
			if got.RecentNotes[0].SummaryTruncated ||
				got.RecentNotes[0].Summary != "线索：正文不进入决策上下文" {
				t.Fatalf("clue row = %+v, want the fixed sentence without a truncation claim", got.RecentNotes[0])
			}
			// The session face (API harness view) uses the same finding clip.
			session := ForSession(v)
			if session.RecentFindings[0].Summary != tc.wantSummary ||
				session.RecentFindings[0].SummaryTruncated != tc.wantFlag {
				t.Fatalf("session finding summary=%q truncated=%v, want %q/%v",
					session.RecentFindings[0].Summary, session.RecentFindings[0].SummaryTruncated,
					tc.wantSummary, tc.wantFlag)
			}
			// The input view is the operator/console copy: its text is complete
			// and the prompt-only flag is never set on it.
			if v.Open[0].Summary != tc.summary || v.Open[0].SummaryTruncated ||
				v.RecentFindings[0].Summary != tc.summary || v.RecentFindings[0].SummaryTruncated {
				t.Fatal("projection mutated the input view")
			}
		})
	}
}

// A running row shows no summary, so it cannot claim one was truncated: even a
// hand-built view carrying a long flagged summary must project to an empty,
// unflagged row. Failure would put `summary_truncated:true` next to an empty
// summary and make a status row look like a clipped one.
func TestRunningRowNeverClaimsSummaryTruncation(t *testing.T) {
	v := View{Running: []Item{{
		ID:               "in_1",
		Status:           "running",
		Summary:          strings.Repeat("细", PromptSummaryRunes+5),
		SummaryTruncated: true,
	}}}
	for name, got := range map[string]View{"prompt": ForPrompt(v), "session": ForSession(v)} {
		if got.Running[0].Summary != "" || got.Running[0].SummaryTruncated {
			t.Fatalf("%s running row = %+v, want no summary and no truncation claim", name, got.Running[0])
		}
	}
}

// Build is the operator/console board: it must not invent the prompt-only flag
// and must keep the full summary. ForPrompt derives the flag from the actual
// clip, and the flag must survive JSON marshaling so the model receives it.
// Failure here means either the operator board claims a clip it never made, or
// the flag never reaches the prompt.
func TestTruncationFlagIsProjectionOnlyAndReachesPromptJSON(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	long := strings.Repeat("细", PromptSummaryRunes+10)
	vuln, err := st.AddFact(model.Fact{Kind: "vuln", Title: "发现", Summary: long})
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.AddFact(model.Fact{Kind: "note", Title: "线索", Summary: long})
	if err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if len(v.RecentFindings) != 1 || v.RecentFindings[0].ID != vuln.ID ||
		len(v.RecentNotes) != 1 || v.RecentNotes[0].ID != note.ID {
		t.Fatalf("fixture rows = findings %+v notes %+v", v.RecentFindings, v.RecentNotes)
	}
	if v.RecentFindings[0].SummaryTruncated || v.RecentNotes[0].SummaryTruncated {
		t.Fatalf("operator board invented summary_truncated: %+v / %+v", v.RecentFindings[0], v.RecentNotes[0])
	}
	if n := len([]rune(v.RecentFindings[0].Summary)); n != len([]rune(long)) {
		t.Fatalf("operator board clipped the finding to %d runes; it must stay full", n)
	}
	rawBuild, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBuild), "summary_truncated") {
		t.Fatal("operator board JSON carries a prompt-only truncation flag")
	}

	prompt := ForPrompt(v)
	if !prompt.RecentFindings[0].SummaryTruncated {
		t.Fatal("prompt finding lost its truncation flag")
	}
	if prompt.RecentNotes[0].SummaryTruncated {
		t.Fatal("prompt clue row claims its fixed sentence was truncated")
	}
	rawPrompt, err := json.Marshal(prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawPrompt), `"summary_truncated":true`) {
		t.Fatalf("prompt JSON does not carry the truncation flag: %s", rawPrompt)
	}
}
