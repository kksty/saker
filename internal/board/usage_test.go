package board

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestTokenTotalsRetainUnknownUsageAndOldRuns(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r, _ := s.AddRun(model.Run{Purpose: "commander"})
	_, _ = s.UpdateRun(r.ID, func(r *model.Run) { r.Status = model.RunDone; r.StartedAt = now.Add(-2 * time.Hour); r.Tokens = 40 })
	r, _ = s.AddRun(model.Run{})
	_, _ = s.UpdateRun(r.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.StartedAt = now.Add(-time.Minute)
		r.Tokens = 30
		r.Usage = model.Usage{Known: true, TotalTokens: 30, InputTokens: 20, OutputTokens: 10, Requests: 1}
	})
	u := Tokens(s, now)
	if u.TotalTokens != 70 || u.HourTokens != 30 || u.UnknownRuns != 1 || u.InputTokens != 20 || u.OutputTokens != 10 {
		t.Fatalf("usage=%+v", u)
	}
}

func TestTokenTotalsKeepAllMissingRequestCounts(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, usage := range []model.Usage{
		{Known: true, TotalTokens: 12, Requests: 3, Missing: 1},
		{Requests: 2, Missing: 2},
	} {
		if _, err := s.AddRun(model.Run{Usage: usage}); err != nil {
			t.Fatal(err)
		}
	}
	got := Tokens(s, time.Now())
	if got.TotalTokens != 12 || got.Requests != 5 || got.MissingUsage != 3 || got.UnknownRuns != 1 {
		t.Fatalf("usage=%+v", got)
	}
}

func TestTokenTotalsIncludeSubagentUsageOnce(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.AddRun(model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	child := model.ChildUsage{Tokens: 12, InputTokens: 9, OutputTokens: 3, UsageKnown: true, UsageRequests: 1}
	s.PublishRunObservation(r.ID, &model.RunObservation{
		ChildUsage: child,
		Children:   map[string]model.ObservedChild{"child": {SessionID: "child"}},
	})
	live := Tokens(s, time.Now())
	if live.SubagentSessions == nil || live.SubagentSessions.Open != 1 {
		t.Fatalf("live sessions = %+v", live.SubagentSessions)
	}
	if live.TotalTokens != 12 || live.SubagentTokens == nil || *live.SubagentTokens != 12 || live.Requests != 1 {
		t.Fatalf("live usage = %+v", live)
	}
	if _, err := s.UpdateRun(r.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.Tokens = 20
		r.Usage = model.Usage{Known: true, TotalTokens: 20, InputTokens: 15, OutputTokens: 5, Requests: 2}
		r.ChildUsage = &child
	}); err != nil {
		t.Fatal(err)
	}
	done := Tokens(s, time.Now())
	if done.TotalTokens != 20 || done.SubagentTokens == nil || *done.SubagentTokens != 12 || done.InputTokens != 15 || done.Requests != 2 {
		t.Fatalf("settled usage = %+v", done)
	}
}

func TestGraphTokenTotalsUseRecordedSplitAndDistinguishMissingUsage(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "trace.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Now()
	if _, err := s.AddRun(model.Run{Usage: model.Usage{Requests: 1, Missing: 1}}); err != nil {
		t.Fatal(err)
	}
	check := func(total int, known bool) {
		t.Helper()
		usage := Tokens(s, now.Add(time.Minute))
		raw, err := json.Marshal(usage)
		if err != nil {
			t.Fatal(err)
		}
		var view struct{ Known *bool }
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatal(err)
		}
		if view.Known == nil || *view.Known != known || usage.TotalTokens != total || usage.HourTokens != total {
			t.Errorf("usage = %s, want known=%t and total/hour=%d", raw, known, total)
		}
	}
	check(0, false)
	if _, err := s.AddRun(model.Run{
		Usage: model.Usage{Known: true, InputTokens: 110, OutputTokens: 20, CachedInputTokens: 70, Requests: 1},
	}); err != nil {
		t.Fatal(err)
	}
	check(130, true)
}
