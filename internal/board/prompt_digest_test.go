package board

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestPromptDigestLabelsTopNAndPointsAtCompleteEnumeration(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for i := 0; i < 45; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("意图 %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 60; i++ {
		if _, err := st.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("观察 %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddGoal(model.Goal{Statement: "目标一"}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Open) != 20 || v.Intents.Pending != 45 || v.Facts.Total != 60 {
		t.Fatalf("fixture shape = open %d pending %d facts %d", len(v.Open), v.Intents.Pending, v.Facts.Total)
	}
	apiJSON, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(apiJSON), "prompt_digest") {
		t.Fatalf("API board leaked the prompt-only digest: %s", apiJSON)
	}
	if v.PromptDigest != nil {
		t.Fatal("Build set a prompt digest on the operator view")
	}

	prompt := ForPrompt(v)
	if prompt.PromptDigest == nil {
		t.Fatal("commander prompt copy has no bounded-list digest")
	}
	d := prompt.PromptDigest
	if !strings.Contains(d.Note, "摘要") || !strings.Contains(d.Note, "未列出") {
		t.Fatalf("digest note does not disclaim completeness: %q", d.Note)
	}
	for _, q := range []string{d.IntentsQuery, d.FactsQuery, d.ChangesQuery, d.GraphQuery, d.FocusQuery} {
		if q == "" {
			t.Fatal("digest is missing a complete enumeration entry")
		}
	}
	byList := map[string]PromptBound{}
	for _, b := range d.Bounded {
		byList[b.List] = b
	}
	cases := []struct {
		list  string
		shown int
		total int
		cut   bool
	}{
		{"pending_frontier", 20, 45, true},
		{"recent_notes", 20, 60, true},
		{"goals.open", 1, 1, false},
	}
	for _, c := range cases {
		got, ok := byList[c.list]
		if !ok {
			t.Fatalf("digest missing list %q", c.list)
		}
		if got.Shown != c.shown || got.Total != c.total || got.Cut != c.cut {
			t.Fatalf("%s digest = %+v, want shown=%d total=%d cut=%v", c.list, got, c.shown, c.total, c.cut)
		}
	}
	for _, zero := range []string{"recent_findings", "goals.needs_review", "waiting_intents", "running_intents", "done_intents"} {
		if _, ok := byList[zero]; ok {
			t.Fatalf("digest kept zero-item list %q: %+v", zero, d.Bounded)
		}
	}

	raw, err := json.Marshal(prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"prompt_digest"`) || !strings.Contains(string(raw), `"cut":true`) {
		t.Fatalf("commander prompt JSON does not carry the digest: %s", raw)
	}
	if v.PromptDigest != nil {
		t.Fatal("ForPrompt mutated the input view")
	}
}

func TestPromptDigestCountsEveryPendingIntentOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pending, _ := st.CreateIntent(model.Intent{Title: "pending"})
	stopped, _ := st.CreateIntent(model.Intent{Title: "stopped"})
	if _, err := st.UpdateIntent(stopped.ID, func(in *model.Intent) {
		in.StoppedBy, in.StoppedReason = model.StopActorOperator, "操作员停止"
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = st.CreateIntent(model.Intent{Title: "another pending"})
	_ = pending

	v := ForPrompt(Build(st, 20))
	byList := map[string]PromptBound{}
	for _, b := range v.PromptDigest.Bounded {
		byList[b.List] = b
	}
	if _, ok := byList["open_intents"]; ok {
		t.Fatal("the prompt should not repeat pending intents in open_intents")
	}
	if len(v.Open) != 0 || len(v.Stopped) != 0 {
		t.Fatalf("duplicate pending lists survived: open=%d stopped=%d", len(v.Open), len(v.Stopped))
	}
	if got := byList["pending_frontier"]; got.Shown != 3 || got.Total != 3 {
		t.Fatalf("pending_frontier digest = %+v, want all pending intents included once", got)
	}
}

func TestPromptDigestZeroBoardIsOmittedAndUncutBoardHasNoQueries(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	empty := ForPrompt(Build(st, 20))
	if empty.PromptDigest != nil {
		t.Fatalf("empty board still carries prompt_digest: %+v", empty.PromptDigest)
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "prompt_digest") || strings.Contains(string(raw), "bounded_lists") {
		t.Fatalf("empty prompt board leaked zero-item digest/query fields: %s", raw)
	}

	if _, err := st.CreateIntent(model.Intent{Title: "唯一待派意图"}); err != nil {
		t.Fatal(err)
	}
	one := ForPrompt(Build(st, 20))
	if one.PromptDigest == nil {
		t.Fatal("board with a real row lost its bounded-list digest")
	}
	d := one.PromptDigest
	if len(d.Bounded) != 1 || d.Bounded[0].List != "pending_frontier" || d.Bounded[0].Cut {
		t.Fatalf("one-row digest = %+v, want only the uncut pending_frontier row", d.Bounded)
	}
	if d.IntentsQuery != "" || d.FactsQuery != "" || d.ChangesQuery != "" || d.GraphQuery != "" || d.FocusQuery != "" {
		t.Fatalf("uncut digest carries enumeration queries that nothing was cut from: %+v", d)
	}
	apiJSON, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"intents_query", "facts_query", "changes_query", "graph_query", "focus_query"} {
		if strings.Contains(string(apiJSON), `"`+omitted+`"`) {
			t.Fatalf("uncut digest still serialized zero-item query %q: %s", omitted, apiJSON)
		}
	}
	if !strings.Contains(d.Note, "摘要") || strings.Contains(d.Note, "下面的 query") {
		t.Fatalf("uncut digest note still points at absent queries: %q", d.Note)
	}
}
