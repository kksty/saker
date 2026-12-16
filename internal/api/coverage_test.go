package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/testutil"
)

// coverageTestServer builds a real project server over a temp ledger. The mux
// is the project surface without the auth gate, so these tests exercise the
// route contract, not credentials.
func coverageTestServer(t *testing.T) (*store.Store, *httptest.Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, t.TempDir(), t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	srv := testutil.NewServer(t, mux)
	t.Cleanup(srv.Close)
	return st, srv
}

// coverageTestGet reads one /api/coverage response. Non-200 bodies still carry
// an error; the caller asserts on the status.
func coverageTestGet(t *testing.T, srv *httptest.Server, query string) (int, coverageListResponse) {
	t.Helper()
	res, err := http.Get(srv.URL + "/api/coverage" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out coverageListResponse
	if res.StatusCode == http.StatusOK {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode, out
}

// coverageTestAddScopeFacts records count endpoint cells on one host; the first
// tested of them carry a result tag and one preserved evidence row. This is the
// "3 discovered, 1 tested" shape the coverage package already defines.
func coverageTestAddScopeFacts(t *testing.T, st *store.Store, intentID string, count, tested int) {
	t.Helper()
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	evidenceID := ""
	if tested > 0 {
		ev, err := st.AddEvidence(model.Evidence{
			IntentID:   intentID,
			Name:       "capture.txt",
			URI:        "case/capture.txt",
			Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
		})
		if err != nil {
			t.Fatal(err)
		}
		evidenceID = ev.ID
	}
	for i := 0; i < count; i++ {
		f := model.Fact{
			IntentID:  intentID,
			EntityRef: "host:10.0.0.5",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: fmt.Sprintf("/route/%02d", i)},
			CreatedAt: seen.Add(time.Duration(i) * time.Minute),
		}
		if i < tested {
			f.ClaimForm = model.ClaimFormObservation
			f.Tags = []string{model.ResultDenied}
			f.EvidenceIDs = []string{evidenceID}
		}
		if _, err := st.AddFact(f); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCoverageEmptyLedgerIsZeroNotAnError pins the honest empty answer: the
// projection exists even before any fact does, so the page can say "no cells"
// instead of treating an empty ledger as a failed read.
func TestCoverageEmptyLedgerIsZeroNotAnError(t *testing.T) {
	_, srv := coverageTestServer(t)

	code, out := coverageTestGet(t, srv, "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if out.Tested != 0 || out.Untested != 0 || len(out.Hosts) != 0 {
		t.Fatalf("empty ledger counts = %d/%d/%d, want 0/0/0", out.Tested, out.Untested, len(out.Hosts))
	}
	if out.Cells == nil || out.BlindSpots == nil || out.Hosts == nil {
		t.Fatalf("empty lists must be JSON arrays, not null: %+v", out)
	}
	if len(out.Cells) != 0 || len(out.BlindSpots) != 0 {
		t.Fatalf("empty ledger returned cells: %+v", out)
	}
	if out.HasMore || out.NextCursor != "" {
		t.Fatalf("empty ledger paging = has_more %v next %q", out.HasMore, out.NextCursor)
	}
	if !strings.Contains(out.Note, "不是整站端点枚举") || !strings.Contains(out.Note, "未知") {
		t.Fatalf("note does not qualify the denominator: %q", out.Note)
	}
}

// TestCoverageThreeCellsOneTested is the basic projection contract: default
// layer blind, the summary always describes the whole scope, and layer picks
// which cells are paged.
func TestCoverageThreeCellsOneTested(t *testing.T) {
	st, srv := coverageTestServer(t)
	coverageTestAddScopeFacts(t, st, "", 3, 1)

	code, out := coverageTestGet(t, srv, "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if out.Tested != 1 || out.Untested != 2 {
		t.Fatalf("tested/untested = %d/%d, want 1/2", out.Tested, out.Untested)
	}
	if len(out.Hosts) != 1 || out.Hosts[0].Host != "10.0.0.5" || out.Hosts[0].Tested != 1 || out.Hosts[0].Untested != 2 {
		t.Fatalf("hosts = %+v, want 10.0.0.5 1/2", out.Hosts)
	}
	if len(out.Cells) != 2 || len(out.BlindSpots) != 2 {
		t.Fatalf("default layer cells/blind = %d/%d, want 2/2", len(out.Cells), len(out.BlindSpots))
	}
	if out.BlindSpots[0].Selector != "/route/01" || out.BlindSpots[1].Selector != "/route/02" {
		t.Fatalf("blind spot order = %q, %q, want /route/01, /route/02", out.BlindSpots[0].Selector, out.BlindSpots[1].Selector)
	}
	for _, c := range out.Cells {
		if c.Tested {
			t.Fatalf("blind layer returned tested cell %+v", c)
		}
	}

	code, tested := coverageTestGet(t, srv, "?layer=tested")
	if code != http.StatusOK || len(tested.Cells) != 1 {
		t.Fatalf("layer=tested = %d %+v, want one tested cell", code, tested.Cells)
	}
	if !tested.Cells[0].Tested || tested.Cells[0].Selector != "/route/00" {
		t.Fatalf("tested cell = %+v, want /route/00", tested.Cells[0])
	}
	if tested.Tested != 1 || tested.Untested != 2 {
		t.Fatalf("layer=tested changed the summary: %d/%d", tested.Tested, tested.Untested)
	}

	code, all := coverageTestGet(t, srv, "?layer=all")
	if code != http.StatusOK || len(all.Cells) != 3 {
		t.Fatalf("layer=all = %d %+v, want three cells", code, all.Cells)
	}

	if code, _ := coverageTestGet(t, srv, "?layer=everything"); code != http.StatusBadRequest {
		t.Fatalf("layer=everything status = %d, want 400", code)
	}
}

// TestCoverageLimitPaging reproduces the paging boundary: the page holds the
// requested layer rows, next_cursor advances by exactly the page size, and the
// summary stays whole-scope instead of shrinking to the visible page.
func TestCoverageLimitPaging(t *testing.T) {
	st, srv := coverageTestServer(t)
	coverageTestAddScopeFacts(t, st, "", 5, 0)

	code, first := coverageTestGet(t, srv, "?limit=2")
	if code != http.StatusOK || len(first.Cells) != 2 || !first.HasMore || first.NextCursor != "2" {
		t.Fatalf("first page = %d cells %d has_more %v next %q", code, len(first.Cells), first.HasMore, first.NextCursor)
	}
	if first.Tested != 0 || first.Untested != 5 {
		t.Fatalf("paged summary = %d/%d, want whole scope 0/5", first.Tested, first.Untested)
	}
	if len(first.BlindSpots) != 5 {
		t.Fatalf("blind glance = %d, want all 5 (bounded at ten)", len(first.BlindSpots))
	}

	code, second := coverageTestGet(t, srv, "?limit=2&cursor="+first.NextCursor)
	if code != http.StatusOK || len(second.Cells) != 2 || !second.HasMore || second.NextCursor != "4" {
		t.Fatalf("second page = %d cells %d has_more %v next %q", code, len(second.Cells), second.HasMore, second.NextCursor)
	}
	if second.Cells[0].Selector != "/route/02" {
		t.Fatalf("second page starts at %q, want /route/02", second.Cells[0].Selector)
	}

	code, last := coverageTestGet(t, srv, "?limit=2&cursor="+second.NextCursor)
	if code != http.StatusOK || len(last.Cells) != 1 || last.HasMore || last.NextCursor != "" {
		t.Fatalf("last page = %d cells %d has_more %v next %q", code, len(last.Cells), last.HasMore, last.NextCursor)
	}

	code, beyond := coverageTestGet(t, srv, "?cursor=99")
	if code != http.StatusOK || len(beyond.Cells) != 0 || beyond.HasMore {
		t.Fatalf("beyond-end page = %d cells %d has_more %v", code, len(beyond.Cells), beyond.HasMore)
	}

	for _, bad := range []string{"?limit=0", "?limit=201", "?limit=x", "?cursor=-1", "?cursor=x"} {
		if code, _ := coverageTestGet(t, srv, bad); code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", bad, code)
		}
	}
}

// TestCoverageIntentFilter keeps the projection to one direction's facts and
// the evidence they cite. The whole-project read must stay untouched, and an
// unknown intent id is a 404 instead of a silently empty denominator.
func TestCoverageIntentFilter(t *testing.T) {
	st, srv := coverageTestServer(t)
	a, err := st.CreateIntent(model.Intent{Title: "方向 A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateIntent(model.Intent{Title: "方向 B"})
	if err != nil {
		t.Fatal(err)
	}
	coverageTestAddScopeFacts(t, st, a.ID, 2, 0)
	coverageTestAddScopeFacts(t, st, b.ID, 1, 1)

	_, all := coverageTestGet(t, srv, "")
	if all.Tested != 1 || all.Untested != 2 {
		t.Fatalf("whole project = %d/%d, want 1/2", all.Tested, all.Untested)
	}

	code, onlyA := coverageTestGet(t, srv, "?intent="+a.ID)
	if code != http.StatusOK {
		t.Fatalf("intent A status = %d", code)
	}
	if onlyA.Tested != 0 || onlyA.Untested != 2 || len(onlyA.BlindSpots) != 2 {
		t.Fatalf("intent A = tested %d untested %d blind %d, want 0/2/2", onlyA.Tested, onlyA.Untested, len(onlyA.BlindSpots))
	}
	for _, c := range onlyA.Cells {
		if c.Host != "10.0.0.5" {
			t.Fatalf("intent A leaked a cell from another intent: %+v", c)
		}
	}

	code, onlyB := coverageTestGet(t, srv, "?intent="+b.ID)
	if code != http.StatusOK || onlyB.Tested != 1 || onlyB.Untested != 0 || len(onlyB.BlindSpots) != 0 {
		t.Fatalf("intent B = %d tested %d untested %d blind %d", code, onlyB.Tested, onlyB.Untested, len(onlyB.BlindSpots))
	}

	if code, _ := coverageTestGet(t, srv, "?intent=in_missing"); code != http.StatusNotFound {
		t.Fatalf("unknown intent status = %d, want 404", code)
	}
}
