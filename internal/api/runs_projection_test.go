package api

// The graph page polls /api/runs every few seconds for a narrow purpose: the
// latest run per direction (status/model/warnings) and the subagent satellites.
// The journal-derived observation payload, note bookkeeping, handoff settlement
// and session locators are provenance the map never draws. `projection=graph`
// drops them from that read only; the default read stays byte-for-byte what
// every other page and every agent already consumes.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestRunsGraphProjectionKeepsMapFieldsAndDropsProvenance(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	run, err := p.Store.AddRun(model.Run{
		IntentID: in.ID, Node: "local", Status: model.RunDone, StartedAt: started,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Model = "route/model-x"
		r.ResolvedProfile = "deep"
		r.Warnings = []string{"evidence path is out of bounds"}
		r.SessionID = "session-1"
		r.SessionURL = "http://host/case"
		r.SessionAgent = "agent-x"
		r.SessionTurn = "turn-9"
		r.LogPath = "runs/" + r.ID + ".jsonl"
		r.EvalReason = "not accepted"
		r.Usage = model.Usage{InputTokens: 100, OutputTokens: 20, TotalTokens: 120, Known: true}
		r.NoteRead = &model.NoteRef{SHA256: "a1", Writer: "executor", Version: 3}
		r.NoteWrites = []model.NoteRef{{SHA256: "b2", Writer: "executor", Version: 4}}
		r.PremiseClaimVersions = map[string]uint64{"f_premise": 2}
		r.ContextFactVersions = map[string]uint64{"f_context": 3}
		r.IntentVersion = 7
		r.NativeSubagentCalls = 2
		r.Observation = &model.RunObservation{
			Cursor:    "cur",
			ToolCalls: []string{"call_1", "call_2"},
			Applied:   []string{"evt_1"},
			Stopped:   "idle window",
			Children: map[string]model.ObservedChild{
				"runtime:child:1": {
					SessionID: "runtime:child:1", RunMode: "background", ContextMode: "fresh",
					Closed: true, Ended: true,
					Usage: model.ChildUsage{Tokens: 42, UsageKnown: true},
					Turns: []model.ObservedTurn{{ID: "turn-1", Ended: true}},
				},
			},
		}
	}); err != nil {
		t.Fatal(err)
	}

	// The default read is unchanged: the provenance fields are still there.
	full := call(t, s, http.MethodGet, "/api/runs", nil)
	if full.Code != http.StatusOK {
		t.Fatalf("GET /api/runs = %d %s", full.Code, full.Body.String())
	}
	for _, field := range []string{`"usage"`, `"note_read"`, `"session_url"`, `"log_path"`, `"tool_calls"`, `"cursor"`} {
		if !strings.Contains(full.Body.String(), field) {
			t.Fatalf("default /api/runs lost %s: %s", field, full.Body.String())
		}
	}

	projected := call(t, s, http.MethodGet, "/api/runs?projection=graph", nil)
	if projected.Code != http.StatusOK {
		t.Fatalf("GET /api/runs?projection=graph = %d %s", projected.Code, projected.Body.String())
	}
	var body struct {
		Runs []model.Run `json:"runs"`
	}
	if err := json.Unmarshal(projected.Body.Bytes(), &body); err != nil {
		t.Fatalf("projection is not valid JSON: %v", err)
	}
	if len(body.Runs) != 1 {
		t.Fatalf("projection returned %d runs, want 1", len(body.Runs))
	}
	got := body.Runs[0]
	// Kept: everything the map's model, run summary line and subagent
	// satellites read.
	if got.ID != run.ID || got.IntentID != in.ID || got.Status != model.RunRunning || got.StartedAt.IsZero() {
		t.Fatalf("projection dropped the run identity: %+v", got)
	}
	if got.Model != "route/model-x" || got.ResolvedProfile != "deep" || len(got.Warnings) != 1 || got.SessionID != "session-1" {
		t.Fatalf("projection dropped a map field: %+v", got)
	}
	if got.PremiseClaimVersions["f_premise"] != 2 || got.ContextFactVersions["f_context"] != 3 || got.IntentVersion != 7 {
		t.Fatalf("projection dropped the frozen versions: %+v", got)
	}
	if got.NativeSubagentCalls != 2 || got.Observation == nil || got.Observation.Stopped != "idle window" {
		t.Fatalf("projection dropped the subagent aggregate: %+v", got.Observation)
	}
	child, ok := got.Observation.Children["runtime:child:1"]
	if !ok || !child.Closed || child.RunMode != "background" || child.Usage.Tokens != 42 || len(child.Turns) != 1 || !child.Turns[0].Ended {
		t.Fatalf("projection dropped observed child state: %+v", child)
	}
	// Usage is kept: the projection drops provenance, not a field whose zero
	// value would read as a different claim ("no known usage").
	if !got.Usage.Known || got.Usage.TotalTokens != 120 {
		t.Fatalf("projection lost token usage: %+v", got.Usage)
	}
	// Dropped: provenance the map never draws.
	if got.NoteRead != nil || got.NoteWrites != nil || got.LogPath != "" || got.SessionURL != "" || got.SessionAgent != "" || got.SessionTurn != "" || got.EvalReason != "" {
		t.Fatalf("projection kept provenance fields: %+v", got)
	}
	if len(got.Observation.ToolCalls) != 0 || len(got.Observation.Applied) != 0 || got.Observation.Cursor != "" {
		t.Fatalf("projection kept the parent tool-call timeline: %+v", got.Observation)
	}
}

// A run watcher must not mistake an empty projection for "the projection was
// dropped": the children map is kept whole, only the parent timeline is gone.
func TestRunsGraphProjectionKeepsEveryObservedChild(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{
		IntentID: in.ID, Node: "local", Status: model.RunDone, StartedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	children := map[string]model.ObservedChild{
		"runtime:a": {SessionID: "runtime:a", RunMode: "foreground", ContextMode: "fork", Turns: []model.ObservedTurn{{ID: "t1", Ended: false}}},
		"runtime:b": {SessionID: "runtime:b", RunMode: "background", ContextMode: "fresh", Closed: true},
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Observation = &model.RunObservation{Children: children, ToolCalls: []string{"call_9"}}
	}); err != nil {
		t.Fatal(err)
	}
	projected := call(t, s, http.MethodGet, "/api/runs?projection=graph", nil)
	var body struct {
		Runs []model.Run `json:"runs"`
	}
	if err := json.Unmarshal(projected.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := body.Runs[0].Observation
	if got == nil || len(got.Children) != 2 {
		t.Fatalf("projection lost observed children: %+v", got)
	}
	if got.Children["runtime:a"].Ended || !got.Children["runtime:b"].Closed {
		t.Fatalf("projection mangled child state: %+v", got.Children)
	}
}
