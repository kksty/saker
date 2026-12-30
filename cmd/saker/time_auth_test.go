package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
)

// Both decision roles read the control plane's time through the same GET
// /p/<project>/api/time handler; the agent token surface must not hide it from
// either the commander or an executor.
func TestTimeRouteIsVisibleToCommanderAndExecutorTokens(t *testing.T) {
	registry := collab.NewRegistry(time.Hour)
	handled := false
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		handled = true
		w.WriteHeader(http.StatusNoContent)
	})
	h := withConsoleAuth(ok, "console-token", registry)

	cases := []struct {
		name string
		in   collab.Identity
	}{
		{"commander", collab.Identity{ProjectID: "p1", ParticipantID: collab.CommanderID, RunID: "r_cmd"}},
		{"executor", collab.Identity{ProjectID: "p1", ParticipantID: collab.ParticipantID("in_1"), IntentID: "in_1", RunID: "r_1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ident, err := registry.Issue(tc.in)
			if err != nil {
				t.Fatalf("issue %s identity: %v", tc.name, err)
			}
			req := httptest.NewRequest(http.MethodGet, "/p/p1/api/time", nil)
			req.Header.Set("Authorization", "Bearer "+ident.Token)
			rec := httptest.NewRecorder()
			handled = false
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent || !handled {
				t.Fatalf("%s GET /p/p1/api/time = %d, want the handler", tc.name, rec.Code)
			}
		})
	}
}
