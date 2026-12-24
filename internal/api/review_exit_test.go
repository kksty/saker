package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestReadinessAllowsLiveAndOmitsReviewFields(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	_ = s
	u, err := st.AddFact(model.Fact{Kind: "vuln", Title: "live finding", Summary: "raw detail"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := st.AddFact(model.Fact{Kind: "vuln", Title: "withdrawn finding", Summary: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(w.ID, "operator", "", "retracted"); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "follow up", FromFactIDs: []string{u.ID, w.ID}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readiness = %d %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	for _, forbidden := range []string{`"review":`, `"review_hint"`, `"self_reference_hint"`} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("readiness JSON still contains %s: %s", forbidden, raw)
		}
	}
	var out intentReadiness
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Premises) != 2 {
		t.Fatalf("premises = %d, want 2", len(out.Premises))
	}
	if out.Premises[0].Status != premiseRecorded || out.Premises[0].Title == "" {
		t.Fatalf("live premise misreported: %+v", out.Premises[0])
	}
	if out.Premises[1].Status != premiseWithdrawn {
		t.Fatalf("withdrawn premise misreported: %+v", out.Premises[1])
	}
}

func TestFocusSessionShowsLiveAndRedactsWithdrawn(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	_ = s
	u, err := st.AddFact(model.Fact{Kind: "service", Title: "live title", Summary: "live summary"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := st.AddFact(model.Fact{Kind: "service", Title: "withdrawn title", Summary: "withdrawn summary"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(w.ID, "operator", "", "retracted"); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "focus task", FromFactIDs: []string{u.ID, w.ID}})
	if err != nil {
		t.Fatal(err)
	}
	req := harnessRequest(http.MethodGet, "/api/focus?intent="+in.ID)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("focus = %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Facts []struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Summary   string `json:"summary"`
			Withdrawn bool   `json:"withdrawn"`
		} `json:"facts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	byID := map[string]struct {
		title, summary string
		withdrawn      bool
	}{}
	for _, f := range page.Facts {
		byID[f.ID] = struct {
			title, summary string
			withdrawn      bool
		}{f.Title, f.Summary, f.Withdrawn}
	}
	if got := byID[u.ID]; got.title != "live title" || got.summary != "live summary" || got.withdrawn {
		t.Fatalf("live fact misreported in focus: %+v", got)
	}
	if got := byID[w.ID]; got.title != "" || got.summary != "" || !got.withdrawn {
		t.Fatalf("withdrawn fact exposed in focus: %+v", got)
	}
}

func TestRemovedVerifierRoutesAndManualVerifyStillWorks(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{body: `{"verdict":"pass","notes":"ok"}`})
	t.Cleanup(func() { s.BeginShutdown(); s.WaitIdle(2 * time.Second) })
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/verifier"},
		{http.MethodPost, "/api/verifier/pause"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "manual verify target", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/facts/"+f.ID+"/verify", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/facts/%s/verify = %d %s, want 202", f.ID, rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool {
		return len(st.Reviews(f.ID)) == 1 && !s.Verifier.Busy(f.ID)
	})
	if got, _ := st.FactByID(f.ID); got.Withdrawn() {
		t.Fatal("a passing review withdrew the fact")
	}
}
