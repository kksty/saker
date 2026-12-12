package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/kksty/saker/internal/collab"
)

// The session board is a fixed battlefield key set: the operator's supervision
// fields (usage, digest, guard, progress, redispatch, ingest, decider) must not
// appear at all — not even as null. Both session roles read the same set.
func boardKeys(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("board is not a JSON object: %v (%s)", err, rec.Body.String())
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestSessionBoardKeySetIsFixed(t *testing.T) {
	s, _ := newBindingServer(t)
	mux := http.NewServeMux()
	s.Register(mux)
	sessionSet := func(ident *collab.Identity) []string {
		req := httptest.NewRequest(http.MethodGet, "/api/board", nil)
		ctx := WithAgentSurface(req.Context())
		if ident != nil {
			ctx = WithIdentity(ctx, *ident)
		}
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("session board = %d %s", rec.Code, rec.Body.String())
		}
		return boardKeys(t, rec)
	}
	want := []string{
		"capacity", "coordination", "coverage_blind_spots", "coverage_summary",
		"done_intents", "evidence", "facts", "frontier", "generated_at", "goals",
		"intents", "open_intents", "playbooks", "recent_findings", "recent_notes",
		"run_attention", "running_intents", "runs", "stopped_intents", "waiting_intents",
	}
	sort.Strings(want)
	executor := collab.Identity{ProjectID: "p1", ParticipantID: "pt_in_x", IntentID: "in_x"}
	commander := collab.Identity{ProjectID: "p1", ParticipantID: collab.CommanderID, RunID: "r_cmd"}
	for name, got := range map[string][]string{
		"executor":  sessionSet(&executor),
		"commander": sessionSet(&commander),
	} {
		if len(got) != len(want) {
			t.Fatalf("%s board keys = %v, want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s board keys = %v, want %v", name, got, want)
			}
		}
	}
}

func TestOperatorBoardKeySetIsSupersetOfBattlefield(t *testing.T) {
	s, _ := newBindingServer(t)
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/board", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator board = %d %s", rec.Code, rec.Body.String())
	}
	got := boardKeys(t, rec)
	allowed := map[string]bool{}
	for _, k := range []string{
		"capacity", "coordination", "coverage_blind_spots", "coverage_summary",
		"done_intents", "evidence", "facts", "frontier", "generated_at", "goals",
		"intents", "open_intents", "playbooks", "recent_findings", "recent_notes",
		"run_attention", "running_intents", "runs", "stopped_intents", "waiting_intents",
		"decider", "project_paused", "project_pause_kind", "project_actions", "guard",
		"usage", "digest", "handoff_warnings", "operator_frontier", "ingest_pending",
		"progress", "redispatch", "ports", "coverage",
		// The operator-facing board already carried these two before the split;
		// they stay on the console surface.
		"operator_scope", "late_after_stop",
	} {
		allowed[k] = true
	}
	for _, k := range got {
		if !allowed[k] {
			t.Fatalf("operator board grew an unlisted key %q: %v", k, got)
		}
	}
	for _, required := range []string{
		"generated_at", "intents", "facts", "evidence", "runs", "goals",
		"open_intents", "running_intents", "recent_findings", "recent_notes",
		"playbooks", "capacity", "decider",
		"project_paused", "usage", "digest",
	} {
		found := false
		for _, k := range got {
			if k == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("operator board lost %q: %v", required, got)
		}
	}
}
