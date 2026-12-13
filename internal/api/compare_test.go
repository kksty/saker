package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

// The compare route is the console's read of docs/03 §7 batch 6. The handler is
// deliberately thin: the contract lives in retrieval.Compare, and these tests
// pin the HTTP shape, the version selectors and the "operator only" surface the
// adjacent fact history read already has.
func newCompareServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	mux := http.NewServeMux()
	s.Register(mux)
	return s, st
}

func TestHTTPFactCompareReturnsDirectAndClaimVersionLinks(t *testing.T) {
	s, st := newCompareServer(t)
	inA, _ := st.CreateIntent(model.Intent{Title: "a"})
	inB, _ := st.CreateIntent(model.Intent{Title: "b"})
	fA, err := st.AddFact(model.Fact{IntentID: inA.ID, Kind: "vuln", Title: "A", Summary: "a"})
	if err != nil {
		t.Fatal(err)
	}
	fB, err := st.AddFact(model.Fact{IntentID: inB.ID, Kind: "vuln", Title: "B", Summary: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "shared", FromFactIDs: []string{fA.ID}, ContextFactIDs: []string{fB.ID}}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+fA.ID+"/compare?with="+fB.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("compare = %d %s", rec.Code, rec.Body.String())
	}
	var out retrieval.CompareResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Basis != retrieval.CompareBasisDirect || out.Direct.SharedCount == 0 {
		t.Fatalf("direct read = %+v", out)
	}
	if out.Left.Links[0].Kind != "fact" || out.Left.Links[0].ClaimVersion != fA.ClaimVersion {
		t.Fatalf("事实深链未带断言版本: %+v", out.Left.Links)
	}
	if out.Snapshot.Seq == 0 || out.ReadAt.IsZero() {
		t.Fatalf("缺少快照/读取时点: %+v", out)
	}

	// Same fact: the claim selector picks the historical assertion version.
	if _, err := st.UpdateFact(fA.ID, func(f *model.Fact) { f.Summary = "a-v2" }); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+fA.ID+"/compare?with="+fA.ID+"&claim=1&with_claim=2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("same-fact compare = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Left.ClaimVersion != 1 || out.Right.ClaimVersion != 2 {
		t.Fatalf("claim selectors = %d / %d, want 1 / 2", out.Left.ClaimVersion, out.Right.ClaimVersion)
	}
	if out.Left.Links[0].ClaimVersion != 1 {
		t.Fatalf("旧版深链 = %+v, want claim_version 1", out.Left.Links)
	}
}

func TestHTTPFactCompareRejectsBadInputAndHidesItselfFromSessions(t *testing.T) {
	s, st := newCompareServer(t)
	in, _ := st.CreateIntent(model.Intent{Title: "a"})
	f, err := st.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)

	cases := []struct {
		path string
		want int
	}{
		{"/api/facts/" + f.ID + "/compare", http.StatusBadRequest},                                // missing with=
		{"/api/facts/" + f.ID + "/compare?with=f_missing", http.StatusNotFound},                   // unknown fact
		{"/api/facts/" + f.ID + "/compare?with=" + f.ID + "&claim=abc", http.StatusBadRequest},    // malformed version
		{"/api/facts/" + f.ID + "/compare?with=" + f.ID + "&with_claim=0", http.StatusBadRequest}, // v0 cannot exist
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s = %d %s, want %d", tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// A harness session never reads review receipts, so the compare surface —
	// which lists them — answers 404 exactly like the fact history read.
	req := httptest.NewRequest(http.MethodGet, "/api/facts/"+f.ID+"/compare?with="+f.ID, nil)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("session compare = %d, want 404", rec.Code)
	}
}

// The console's deep links use the existing record-param pattern: `?view=graph`
// with `fact=`/`claim=` for one assertion version and the graph hash for an
// intent. The backend only has to expose the ids; this guard records that the
// compare read does not invent a second addressing scheme.
func TestHTTPFactCompareExposesIntentIDsForGraphDeepLinks(t *testing.T) {
	s, st := newCompareServer(t)
	producer, _ := st.CreateIntent(model.Intent{Title: "producer"})
	f, err := st.AddFact(model.Fact{IntentID: producer.ID, Kind: "note", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	consumer, _ := st.CreateIntent(model.Intent{Title: "consumer", FromFactIDs: []string{f.ID}})

	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+f.ID+"/compare?with="+f.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("compare = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"kind":"intent"`, producer.ID, consumer.ID} {
		if !strings.Contains(body, want) {
			t.Fatalf("compare body misses %s: %s", want, body)
		}
	}
}
