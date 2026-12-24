package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestVerifyPendingCoversOnlyReviewableLiveFacts(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	s, st, mux := newBatchServer(t, ex)
	vuln := addVerifyFact(t, st, "vuln")
	cred := addVerifyFact(t, st, "cred")
	host := addVerifyFact(t, st, "host")
	withdrawn := addWithdrawnFact(t, st, "vuln")

	code, out := doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusAccepted {
		t.Fatalf("batch = %d %v, want 202", code, out)
	}
	if out["queued"] != float64(2) || out["skipped"] != float64(0) {
		t.Fatalf("batch counts = %v, want queued 2 skipped 0", out)
	}
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
	if got := st.Reviews(vuln.ID); len(got) != 1 || got[0].Verdict != "pass" {
		t.Fatalf("vuln reviews = %+v, want one pass", got)
	}
	if got := st.Reviews(cred.ID); len(got) != 1 {
		t.Fatalf("cred reviews = %d, want 1", len(got))
	}
	if got := st.Reviews(host.ID); len(got) != 0 {
		t.Fatalf("host (observation) was reviewed: %+v", got)
	}
	if got := st.Reviews(withdrawn.ID); len(got) != 0 {
		t.Fatalf("withdrawn fact was reviewed: %+v", got)
	}
	for _, f := range []model.Fact{vuln, cred} {
		now, _ := st.FactByID(f.ID)
		if now.Withdrawn() || now.ClaimVersion != f.ClaimVersion || now.ClaimHash != f.ClaimHash {
			t.Fatalf("batch changed %s: %+v -> %+v", f.ID, f, now)
		}
	}
}

func TestVerifyPendingRefusesASecondBatch(t *testing.T) {
	block := make(chan struct{})
	ex := &batchExec{block: block}
	s, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	code, out := doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusAccepted {
		t.Fatalf("first batch = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return s.Verifier.Busy(f.ID) })

	code, out = doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusConflict {
		t.Fatalf("second batch = %d %v, want 409", code, out)
	}
	close(block)
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
}

func TestVerifyPendingCountsBusyFactsAsSkipped(t *testing.T) {
	block := make(chan struct{})
	ex := &batchExec{block: block}
	s, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify"); code != http.StatusAccepted {
		t.Fatalf("single verify = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return s.Verifier.Busy(f.ID) })

	code, out := doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusOK {
		t.Fatalf("batch with only a busy fact = %d %v, want 200", code, out)
	}
	if out["queued"] != float64(0) || out["skipped"] != float64(1) {
		t.Fatalf("batch counts = %v, want queued 0 skipped 1", out)
	}
	close(block)
	waitFor(t, 5*time.Second, func() bool { return !s.Verifier.Busy(f.ID) })
}

func TestVerifyPendingWithoutAReviewer(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	mux := http.NewServeMux()
	s.Register(mux)
	code, out := doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("batch without verifier = %d %v, want 503", code, out)
	}
}

func TestReportPrecheckCountsLiveAndWithdrawnFindings(t *testing.T) {
	ex := &batchExec{}
	_, st, mux := newBatchServer(t, ex)
	addVerifyFact(t, st, "vuln")
	addVerifyFact(t, st, "cred")
	addWithdrawnFact(t, st, "vuln")
	addVerifyFact(t, st, "host")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/reports/precheck", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("precheck = %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["reportable"] != float64(2) || out["withdrawn"] != float64(1) {
		t.Fatalf("precheck = %v, want reportable 2 withdrawn 1", out)
	}
	if out["cited"] != float64(0) {
		t.Fatalf("precheck cited = %v, want 0", out["cited"])
	}
	if unreported, _ := out["unreported"].(map[string]any); unreported["total"] != float64(2) {
		t.Fatalf("precheck unreported = %v, want total 2", out["unreported"])
	}
	if out["running"] != false {
		t.Fatalf("precheck running = %v, want false", out["running"])
	}
}
