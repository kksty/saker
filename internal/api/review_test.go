package api

import (
	"encoding/json"
	"github.com/kksty/saker/internal/testutil"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func newReviewServer(t *testing.T, kind string) (*Server, *httptest.Server, model.Fact) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: kind, Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := testutil.NewServer(t, mux)
	t.Cleanup(srv.Close)
	return s, srv, f
}

func postReview(t *testing.T, srv *httptest.Server, factID, body string) (int, map[string]any) {
	t.Helper()
	res, err := http.Post(srv.URL+"/api/facts/"+factID+"/review", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestManualRejectAppendsRecordWithoutChangingFact(t *testing.T) {
	s, srv, f := newReviewServer(t, "vuln")
	before, _ := s.Store.FactByID(f.ID)
	code, out := postReview(t, srv, f.ID, `{"verdict":"reject","notes":"重跑 403，结论不成立"}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %+v", code, out)
	}
	got, _ := s.Store.FactByID(f.ID)
	if got.Withdrawn() {
		t.Fatal("a human verdict withdrew the fact")
	}
	if got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("a human verdict moved the assertion: v%d/%s -> v%d/%s",
			before.ClaimVersion, before.ClaimHash, got.ClaimVersion, got.ClaimHash)
	}
	reviews := s.Store.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "reject" || reviews[0].Notes == "" {
		t.Fatalf("review not recorded: %+v", reviews)
	}
	if reviews[0].VerifierRun != "" {
		t.Fatal("a human verdict must not claim a verifier run")
	}
	if reviews[0].ClaimVersion != f.ClaimVersion {
		t.Fatalf("record bound to v%d, fact is v%d", reviews[0].ClaimVersion, f.ClaimVersion)
	}
	rec, _ := out["review"].(map[string]any)
	if rec["verdict"] != "reject" {
		t.Fatalf("response review = %+v", out["review"])
	}
}

func TestManualPassIsRecordedAsAHumanVerdict(t *testing.T) {
	s, srv, f := newReviewServer(t, "vuln")
	code, out := postReview(t, srv, f.ID, `{"verdict":"pass","notes":"按原件重放通过"}`)
	if code != http.StatusOK {
		t.Fatalf("manual pass = %d %+v", code, out)
	}
	reviews := s.Store.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "pass" || reviews[0].VerifierRun != "" {
		t.Fatalf("reviews = %+v, want one human pass with no verifier run", reviews)
	}
	if got, _ := s.Store.FactByID(f.ID); got.Withdrawn() {
		t.Fatal("a manual pass changed the fact")
	}
}

func TestManualReviewRequiresReason(t *testing.T) {
	_, srv, f := newReviewServer(t, "vuln")
	code, _ := postReview(t, srv, f.ID, `{"verdict":"reject","notes":"   "}`)
	if code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: a verdict without a reason loses work", code)
	}
}

func TestManualReviewRejectsUnknownVerdict(t *testing.T) {
	_, srv, f := newReviewServer(t, "vuln")
	code, _ := postReview(t, srv, f.ID, `{"verdict":"confirmed","notes":"旧词汇"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: only pass/reject/needs_evidence are verdicts", code)
	}
}

func TestManualReviewOnlyForReportableKinds(t *testing.T) {
	_, srv, f := newReviewServer(t, "note")
	code, _ := postReview(t, srv, f.ID, `{"verdict":"reject","notes":"x"}`)
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: notes never reach a report", code)
	}
}

func TestManualReviewsAreAppendOnly(t *testing.T) {
	s, srv, f := newReviewServer(t, "vuln")
	if code, _ := postReview(t, srv, f.ID, `{"verdict":"reject","notes":"判错了"}`); code != http.StatusOK {
		t.Fatalf("first verdict = %d", code)
	}
	if code, _ := postReview(t, srv, f.ID, `{"verdict":"needs_evidence","notes":"撤销驳回，改记证据不足"}`); code != http.StatusOK {
		t.Fatalf("second verdict = %d", code)
	}
	got, _ := s.Store.FactByID(f.ID)
	if got.Withdrawn() {
		t.Fatal("appending a later verdict changed the fact")
	}
	reviews := s.Store.Reviews(f.ID)
	if len(reviews) != 2 {
		t.Fatalf("reviews = %d, want 2 (append-only)", len(reviews))
	}
	verdicts := map[string]bool{}
	for _, r := range reviews {
		verdicts[r.Verdict] = true
	}
	if !verdicts["reject"] || !verdicts["needs_evidence"] {
		t.Fatalf("an earlier record was overwritten: %+v", reviews)
	}
}
