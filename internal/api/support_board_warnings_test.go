package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A fact has no verification state: a live row (review record or not) reaches
// the board's fact projection, and only withdrawal removes its text.
func TestSessionBoardShowsLiveFacts(t *testing.T) {
	s, _ := newBindingServer(t)
	f, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "SYNTHETIC-PRIVATE", SourceRef: "synthetic-ref"})
	if err != nil {
		t.Fatal(err)
	}
	operator := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	session := serveMux(t, s, harnessRequest(http.MethodGet, "/api/board"))
	if operator.Code != http.StatusOK || !strings.Contains(operator.Body.String(), f.Title) {
		t.Fatalf("operator board lost the fact: %d %s", operator.Code, operator.Body)
	}
	body := session.Body.String()
	if session.Code != http.StatusOK || !strings.Contains(body, f.ID) ||
		!strings.Contains(body, f.Title) {
		t.Fatalf("unexpected session fact projection: %d %s", session.Code, body)
	}
}

// The operator can ignore a finished direction's non-fatal handoff warnings.
// The run row keeps the text for audit, but the board's handoff_warnings stops
// counting it, so "2 个历史 run" can go back to 0 without rewriting the ledger.
func TestDismissRunWarningsHidesBoardRow(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "已结束意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Warnings = []string{"历史交接告警"}
	}); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/runs/"+run.ID+"/warnings/dismiss", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d: %s", rec.Code, rec.Body.String())
	}
	got, ok := s.Store.GetRun(run.ID)
	if !ok || !got.WarningsDismissed {
		t.Fatalf("run warnings_dismissed = %+v", got)
	}

	board := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if board.Code != http.StatusOK {
		t.Fatalf("board = %d: %s", board.Code, board.Body.String())
	}
	var body struct {
		HandoffWarnings []struct {
			Run string `json:"run"`
		} `json:"handoff_warnings"`
	}
	if err := json.Unmarshal(board.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, row := range body.HandoffWarnings {
		if row.Run == run.ID {
			t.Fatalf("dismissed run still on the board: %s", board.Body.String())
		}
	}
}

// The board's handoff_warnings are per-run text. A report or verification run
// is operator-side post-processing, so its warnings must not reach a harness
// session's board: they would name a support run and leak its outcome
// (docs/01-architecture.md §8).
func TestBoardHandoffWarningsHideSupportRunsFromSessions(t *testing.T) {
	s, _ := newBindingServer(t)

	dirRun, err := s.Store.AddRun(model.Run{IntentID: "in_direction"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(dirRun.ID, func(r *model.Run) {
		r.Warnings = []string{"意图 run 的交接告警"}
	}); err != nil {
		t.Fatal(err)
	}
	verifyRun, err := s.Store.AddRun(model.Run{IntentID: "in_direction", Purpose: "verifier"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(verifyRun.ID, func(r *model.Run) {
		r.Warnings = []string{"复核 run 的交接告警"}
	}); err != nil {
		t.Fatal(err)
	}

	decode := func(req *http.Request) []map[string]any {
		t.Helper()
		rec := serveMux(t, s, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("board = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			HandoffWarnings []map[string]any `json:"handoff_warnings"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode board: %v (%s)", err, rec.Body.String())
		}
		return body.HandoffWarnings
	}
	ids := func(rows []map[string]any) map[string]bool {
		out := map[string]bool{}
		for _, row := range rows {
			if id, ok := row["run"].(string); ok {
				out[id] = true
			}
		}
		return out
	}

	// The session board has no warning list at all; not even the direction
	// run's warning is part of the battlefield.
	session := harnessRequest(http.MethodGet, "/api/board")
	rec := serveMux(t, s, session)
	var sessionBody map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &sessionBody); err != nil {
		t.Fatalf("decode session board: %v (%s)", err, rec.Body.String())
	}
	if _, ok := sessionBody["handoff_warnings"]; ok {
		t.Fatalf("session board carries the operator warning list: %s", rec.Body.String())
	}

	operator := ids(decode(httptest.NewRequest(http.MethodGet, "/api/board", nil)))
	if !operator[dirRun.ID] || !operator[verifyRun.ID] {
		t.Fatalf("operator board must keep every run warning: %v", operator)
	}
}
