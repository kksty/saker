package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

type factVersionResponse struct {
	Fact                   map[string]any   `json:"fact"`
	Version                uint64           `json:"version"`
	Evidence               []model.Evidence `json:"evidence"`
	Reviews                []model.Review   `json:"reviews"`
	Historical             bool             `json:"historical"`
	Selection              string           `json:"selection"`
	RequestedClaimVersion  *uint64          `json:"requested_claim_version"`
	RequestedRecordVersion *uint64          `json:"requested_record_version"`
	CurrentClaimVersion    uint64           `json:"current_claim_version"`
	CurrentRecordVersion   uint64           `json:"current_record_version"`
	RecordVersion          uint64           `json:"record_version"`
	ClaimVersion           uint64           `json:"claim_version"`
	ClaimHash              string           `json:"claim_hash"`
}

func decodeFactVersionResponse(t *testing.T, rec *httptest.ResponseRecorder) (int, factVersionResponse) {
	t.Helper()
	var out factVersionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return rec.Code, out
}

// The explicit version read is the P0 historical-traceability path: a current
// read keeps the session mask, an old assertion reads its last historical row
// (with that row's evidence and no review records), an exact record version can
// read the body before withdrawal, and unknown versions never fall back to the
// current row.
func TestFactVersionReadSessionAndOperator(t *testing.T) {
	f := newAgentFixture(t)
	e1, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: "in_1/old.txt", Name: "old.txt"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: "in_1/new.txt", Name: "new.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "vuln", Title: "v1 title", Summary: "old summary", Doc: "old doc",
		Origin: model.OriginDeclared, EvidenceIDs: []string{e1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, v1Record, _ := f.p.Store.FactVersion(fact.ID)
	if _, err := f.p.Store.UpdateFact(fact.ID, func(cur *model.Fact) { cur.Title = "v1 title edited" }); err != nil {
		t.Fatal(err)
	}
	_, v1TitleRecord, _ := f.p.Store.FactVersion(fact.ID)
	if _, err := f.p.Store.UpdateFact(fact.ID, func(cur *model.Fact) {
		cur.Title, cur.Summary, cur.Doc, cur.EvidenceIDs = "v2 title", "new summary", "new doc", []string{e2.ID}
	}); err != nil {
		t.Fatal(err)
	}
	_, v2Record, _ := f.p.Store.FactVersion(fact.ID)
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "verifier-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.WithdrawFact(fact.ID, "operator", "", "wrong observation"); err != nil {
		t.Fatal(err)
	}
	_, withdrawnRecord, _ := f.p.Store.FactVersion(fact.ID)

	path := func(query string) string {
		if query == "" {
			return "/api/facts/" + fact.ID
		}
		return "/api/facts/" + fact.ID + "?" + query
	}
	session := func(query string) (int, factVersionResponse) {
		return decodeFactVersionResponse(t, f.call(t, f.srcID, http.MethodGet, path(query), nil))
	}
	operator := func(query string) (int, factVersionResponse) {
		return decodeFactVersionResponse(t, call(t, f.srv, http.MethodGet, path(query), nil))
	}

	// Default/current read: the session still gets the withheld placeholder and
	// no evidence, while the metadata names the current versions.
	code, cur := session("")
	if code != http.StatusOK || cur.Fact["withheld"] == nil || cur.Fact["doc"] != nil || len(cur.Evidence) != 0 || len(cur.Reviews) != 0 {
		t.Fatalf("session current read = %d %+v", code, cur)
	}
	if cur.Historical || cur.Selection != "current" || cur.ClaimVersion != 2 || cur.RecordVersion != withdrawnRecord ||
		cur.CurrentClaimVersion != 2 || cur.CurrentRecordVersion != withdrawnRecord || cur.Version != withdrawnRecord ||
		cur.ClaimHash == "" || cur.Fact["withdrawn"] != true {
		t.Fatalf("session current metadata = %+v", cur)
	}

	// Selecting the current claim must not bypass the current mask.
	code, curClaim := session("claim_version=2")
	if code != http.StatusOK || curClaim.Historical || curClaim.Selection != "claim_version" ||
		curClaim.RequestedClaimVersion == nil || *curClaim.RequestedClaimVersion != 2 ||
		curClaim.Fact["withheld"] == nil || curClaim.Fact["doc"] != nil || len(curClaim.Evidence) != 0 {
		t.Fatalf("session current-claim read = %d %+v", code, curClaim)
	}
	// Selecting the current record version is likewise the current projection,
	// not a way around the withdrawn row's placeholder.
	code, curRecord := session("record_version=" + uintText(withdrawnRecord))
	if code != http.StatusOK || curRecord.Historical || curRecord.Selection != "record_version" ||
		curRecord.RequestedRecordVersion == nil || *curRecord.RequestedRecordVersion != withdrawnRecord ||
		curRecord.Fact["withheld"] == nil || curRecord.Fact["doc"] != nil || len(curRecord.Evidence) != 0 {
		t.Fatalf("session current-record read = %d %+v", code, curRecord)
	}

	// Old assertion: last row of v1 (title edit included), its evidence, no review.
	code, oldClaim := session("claim_version=1")
	if code != http.StatusOK || !oldClaim.Historical || oldClaim.Selection != "claim_version" ||
		oldClaim.ClaimVersion != 1 || oldClaim.RecordVersion != v1TitleRecord || oldClaim.CurrentClaimVersion != 2 ||
		oldClaim.CurrentRecordVersion != withdrawnRecord || oldClaim.RequestedClaimVersion == nil ||
		*oldClaim.RequestedClaimVersion != 1 || oldClaim.Fact["title"] != "v1 title edited" ||
		oldClaim.Fact["summary"] != "old summary" || oldClaim.Fact["doc"] != "old doc" ||
		oldClaim.Fact["withdrawn"] != false || len(oldClaim.Evidence) != 1 || oldClaim.Evidence[0].ID != e1.ID ||
		len(oldClaim.Reviews) != 0 || oldClaim.Version != v1TitleRecord || oldClaim.ClaimHash == cur.ClaimHash {
		t.Fatalf("session claim v1 read = %d %+v", code, oldClaim)
	}

	// Exact pre-withdrawal record of the current claim: raw body and evidence.
	code, preWithdraw := session("record_version=" + uintText(v2Record))
	if code != http.StatusOK || !preWithdraw.Historical || preWithdraw.Selection != "record_version" ||
		preWithdraw.ClaimVersion != 2 || preWithdraw.RecordVersion != v2Record ||
		preWithdraw.RequestedRecordVersion == nil || *preWithdraw.RequestedRecordVersion != v2Record ||
		preWithdraw.Fact["title"] != "v2 title" || preWithdraw.Fact["doc"] != "new doc" ||
		preWithdraw.Fact["withdrawn"] != false || len(preWithdraw.Evidence) != 1 || preWithdraw.Evidence[0].ID != e2.ID ||
		len(preWithdraw.Reviews) != 0 {
		t.Fatalf("session pre-withdrawal record read = %d %+v", code, preWithdraw)
	}

	// Old record before the title edit returns the earlier title too.
	code, oldRecord := session("record_version=" + uintText(v1Record))
	if code != http.StatusOK || !oldRecord.Historical || oldRecord.ClaimVersion != 1 ||
		oldRecord.Fact["title"] != "v1 title" || oldRecord.Fact["doc"] != "old doc" ||
		len(oldRecord.Evidence) != 1 || oldRecord.Evidence[0].ID != e1.ID {
		t.Fatalf("session old record read = %d %+v", code, oldRecord)
	}

	// Operator keeps the full current row (including a withdrawn body), its
	// evidence and its review records; old versions keep the same review list.
	code, opCur := operator("")
	if code != http.StatusOK || opCur.Historical || opCur.Fact["doc"] != "new doc" || opCur.Fact["withdrawn"] != true ||
		len(opCur.Evidence) != 1 || opCur.Evidence[0].ID != e2.ID || len(opCur.Reviews) != 1 {
		t.Fatalf("operator current read = %d %+v", code, opCur)
	}
	code, opOld := operator("claim_version=1")
	if code != http.StatusOK || !opOld.Historical || opOld.Fact["doc"] != "old doc" ||
		len(opOld.Evidence) != 1 || opOld.Evidence[0].ID != e1.ID || len(opOld.Reviews) != 1 ||
		opOld.RecordVersion != v1TitleRecord {
		t.Fatalf("operator claim v1 read = %d %+v", code, opOld)
	}
	code, opPre := operator("record_version=" + uintText(v2Record))
	if code != http.StatusOK || !opPre.Historical || opPre.Fact["doc"] != "new doc" || opPre.Fact["withdrawn"] != false ||
		len(opPre.Evidence) != 1 || opPre.Evidence[0].ID != e2.ID || len(opPre.Reviews) != 1 {
		t.Fatalf("operator pre-withdrawal read = %d %+v", code, opPre)
	}

	// Invalid selectors are 400; missing/future versions are 404. Neither returns
	// the current row.
	for _, query := range []string{
		"claim_version=0", "record_version=0", "claim_version=-1", "claim_version=abc",
		"record_version=abc", "claim_version=1&record_version=1", "claim_version=",
	} {
		code, body := session(query)
		if code != http.StatusBadRequest {
			t.Fatalf("session %s = %d, want 400: %+v", query, code, body)
		}
	}
	for _, query := range []string{"claim_version=3", "claim_version=9", "record_version=99"} {
		code, body := session(query)
		if code != http.StatusNotFound || body.Fact != nil {
			t.Fatalf("session %s = %d %+v, want 404 without fact", query, code, body)
		}
	}
}

func uintText(v uint64) string {
	return strconv.FormatUint(v, 10)
}

// A missing fact still answers the same 404 with or without a selector.
func TestFactVersionMissingFact(t *testing.T) {
	f := newAgentFixture(t)
	rec := f.call(t, f.srcID, http.MethodGet, "/api/facts/f_missing?claim_version=1", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "fact not found") {
		t.Fatalf("missing fact = %d %s", rec.Code, rec.Body.String())
	}
}
