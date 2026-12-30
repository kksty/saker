package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/report"
	"github.com/kksty/saker/internal/store"
)

func writeReportFixture(t *testing.T, caseRoot, id, status, findings string, withFindings bool) {
	t.Helper()
	files := map[string]string{report.IndexFile: "# fixture"}
	if withFindings {
		files[report.Findings] = findings
	}
	writeReportDir(t, caseRoot, id, report.Meta{
		Status: status, SourceDigest: "fixture", ScopeDigest: report.ScopeDigest(""),
	}, files)
}

func findingsCiting(factIDs ...string) string {
	rows := make([]report.Finding, 0, len(factIDs))
	for _, id := range factIDs {
		rows = append(rows, report.Finding{Fact: id, FactClaimVersion: 1, Title: "fixture"})
	}
	b, _ := json.Marshal(rows)
	return string(b)
}

func findingsCitingVersion(factID string, version uint64) string {
	rows := []report.Finding{{Fact: factID, FactClaimVersion: version, Title: "fixture"}}
	b, _ := json.Marshal(rows)
	return string(b)
}

func precheck(t *testing.T, mux *http.ServeMux) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/reports/precheck", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("precheck = %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func unreportedOf(t *testing.T, out map[string]any) (float64, []map[string]any) {
	t.Helper()
	raw, ok := out["unreported"].(map[string]any)
	if !ok {
		t.Fatalf("precheck has no unreported projection: %v", out)
	}
	total, _ := raw["total"].(float64)
	items, _ := raw["items"].([]any)
	list := make([]map[string]any, 0, len(items))
	for _, it := range items {
		row, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("unreported item = %v", it)
		}
		list = append(list, row)
	}
	return total, list
}

func citedOf(t *testing.T, out map[string]any) float64 {
	t.Helper()
	cited, ok := out["cited"].(float64)
	if !ok {
		t.Fatalf("precheck has no cited count: %v", out)
	}
	return cited
}

func TestReportPrecheckNamesLiveFactsNoReportCites(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	cited := addVerifyFact(t, st, "vuln")
	loose := addVerifyFact(t, st, "cred")
	addWithdrawnFact(t, st, "vuln")
	writeReportFixture(t, s.CaseRoot, "r-stale", report.StatusReady, findingsCiting(cited.ID), true)

	out := precheck(t, mux)
	if out["reportable"] != float64(2) || out["withdrawn"] != float64(1) {
		t.Fatalf("precheck = %v, want reportable 2 withdrawn 1", out)
	}
	if out["cited"] != float64(1) {
		t.Fatalf("precheck cited = %v, want the one covered fact", out["cited"])
	}
	total, items := unreportedOf(t, out)
	if total != 1 || len(items) != 1 || items[0]["fact"] != loose.ID {
		t.Fatalf("unreported = %v/%v, want only %s", total, items, loose.ID)
	}
	if items[0]["title"] != loose.Title {
		t.Fatalf("unreported title = %v, want %q", items[0]["title"], loose.Title)
	}
	if note, _ := out["unreported"].(map[string]any)["note"].(string); note == "" {
		t.Fatal("unreported projection must state its version boundary")
	}
	if unreadable, _ := out["unreported"].(map[string]any)["unreadable"].([]any); len(unreadable) != 0 {
		t.Fatalf("unreadable = %v, want none", unreadable)
	}
}

func TestReportPrecheckCountsMergedCitationsByClaimVersion(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	first := addVerifyFact(t, st, "vuln")
	second := addVerifyFact(t, st, "vuln")
	finding := report.Finding{Fact: first.ID, FactClaimVersion: first.ClaimVersion}
	finding.Merged = []report.FindingCitation{{Fact: second.ID, FactClaimVersion: second.ClaimVersion}}
	write := func() {
		raw, err := json.Marshal([]report.Finding{finding})
		if err != nil {
			t.Fatal(err)
		}
		writeReportFixture(t, s.CaseRoot, "r-merged", report.StatusReady, string(raw), true)
	}
	write()
	if cited := citedOf(t, precheck(t, mux)); cited != 2 {
		t.Fatalf("cited = %v, want both source facts", cited)
	}
	finding.Merged[0].FactClaimVersion++
	write()
	out := precheck(t, mux)
	total, items := unreportedOf(t, out)
	if citedOf(t, out) != 1 || total != 1 || len(items) != 1 || items[0]["fact"] != second.ID {
		t.Fatalf("precheck = %+v, want only %s uncovered", out, second.ID)
	}
}

func TestReportPrecheckFlagsUnreadableReportRows(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	addVerifyFact(t, st, "vuln")
	writeReportFixture(t, s.CaseRoot, "r-broken", report.StatusReady, "{not json", true)
	writeReportFixture(t, s.CaseRoot, "r-draft", report.StatusDraft, "", false)

	out := precheck(t, mux)
	total, _ := unreportedOf(t, out)
	if total != 1 {
		t.Fatalf("unreported total = %v, want 1", total)
	}
	if cited := citedOf(t, out); cited != 0 {
		t.Fatalf("cited = %v, want an unreadable report to cover nothing", cited)
	}
	raw := out["unreported"].(map[string]any)
	unreadable, _ := raw["unreadable"].([]any)
	if len(unreadable) != 1 || unreadable[0] != "r-broken" {
		t.Fatalf("unreadable = %v, want [r-broken]", unreadable)
	}
}

func evidenceFact(t *testing.T, s *Server, st *store.Store) (model.Fact, model.Evidence, string) {
	t.Helper()
	rel := "in_1/proof.txt"
	abs := filepath.Join(s.CaseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("admitted proof")
	if err := os.WriteFile(abs, body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: rel, Name: "proof.txt", Size: int64(len(body)),
		Digest: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "需要原件的结论",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-proof"}); err != nil {
		t.Fatal(err)
	}
	f, _ = st.FactByID(f.ID)
	return f, ev, abs
}

func evidencePrecheckOf(t *testing.T, mux *http.ServeMux) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/reports/precheck?evidence=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("evidence precheck = %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	raw, ok := out["evidence"].(map[string]any)
	if !ok {
		t.Fatalf("precheck has no evidence scan: %v", out)
	}
	return raw
}

func evidenceRows(t *testing.T, raw map[string]any, key string) []map[string]any {
	t.Helper()
	items, _ := raw[key].([]any)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		row, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("%s row = %v", key, it)
		}
		out = append(out, row)
	}
	return out
}

func TestReportPrecheckEvidenceNamesMissingAndAlteredOriginals(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	fact, ev, abs := evidenceFact(t, s, st)

	if raw := evidencePrecheckOf(t, mux); len(evidenceRows(t, raw, "missing")) != 0 || len(evidenceRows(t, raw, "conflicts")) != 0 {
		t.Fatalf("complete evidence was flagged: %v", raw)
	}

	if out := precheck(t, mux); out["evidence"] != nil {
		t.Fatalf("the light precheck ran the evidence scan: %v", out)
	}

	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	raw := evidencePrecheckOf(t, mux)
	missing := evidenceRows(t, raw, "missing")
	if len(missing) != 1 || missing[0]["evidence"] != ev.ID || missing[0]["kind"] != report.EvidenceMissing {
		t.Fatalf("missing = %v, want evidence %s", missing, ev.ID)
	}
	facts, _ := missing[0]["fact_ids"].([]any)
	if len(facts) != 1 || facts[0] != fact.ID {
		t.Fatalf("missing issue facts = %v, want %s", facts, fact.ID)
	}

	if err := os.WriteFile(abs, []byte("altered proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw = evidencePrecheckOf(t, mux)
	if len(evidenceRows(t, raw, "missing")) != 0 {
		t.Fatalf("altered bytes reported as missing: %v", raw)
	}
	conflicts := evidenceRows(t, raw, "conflicts")
	if len(conflicts) != 1 || conflicts[0]["evidence"] != ev.ID || conflicts[0]["kind"] != report.EvidenceDigestMismatch {
		t.Fatalf("conflicts = %v, want evidence %s", conflicts, ev.ID)
	}
	facts, _ = conflicts[0]["fact_ids"].([]any)
	if len(facts) != 1 || facts[0] != fact.ID {
		t.Fatalf("conflict facts = %v, want %s", facts, fact.ID)
	}

	g := &report.Generator{Store: st, CaseRoot: s.CaseRoot}
	if err := g.Preflight(); err == nil {
		t.Fatal("generation preflight accepted altered bytes")
	}
}

func TestReportPrecheckCountsCoverageByClaimVersion(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	fact := addVerifyFact(t, st, "vuln")
	writeReportFixture(t, s.CaseRoot, "r-v1", report.StatusReady, findingsCitingVersion(fact.ID, 1), true)

	out := precheck(t, mux)
	if total, _ := unreportedOf(t, out); total != 0 {
		t.Fatalf("a v1 report should cover the v1 fact, total = %v", total)
	}
	if cited := citedOf(t, out); cited != 1 {
		t.Fatalf("cited = %v, want the v1 fact covered", cited)
	}

	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "corrected claim" }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "run-proof-2"}); err != nil {
		t.Fatal(err)
	}
	out = precheck(t, mux)
	total, items := unreportedOf(t, out)
	if total != 1 || len(items) != 1 || items[0]["fact"] != fact.ID {
		t.Fatalf("v2 must be unreported, got %v/%v", total, items)
	}
	if cited := citedOf(t, out); cited != 0 {
		t.Fatalf("cited = %v, want the corrected assertion uncovered", cited)
	}
	previous, _ := items[0]["previous"].([]any)
	if len(previous) != 1 {
		t.Fatalf("historical citation lost: %v", items[0])
	}
	row, _ := previous[0].(map[string]any)
	if row["report"] != "r-v1" || row["claim_version"] != float64(1) {
		t.Fatalf("previous = %v, want r-v1 at v1", row)
	}

	writeReportFixture(t, s.CaseRoot, "r-legacy", report.StatusReady, findingsCitingVersion(fact.ID, 0), true)
	out = precheck(t, mux)
	total, items = unreportedOf(t, out)
	if total != 1 {
		t.Fatalf("a version-unknown citation must not cover v2, total = %v", total)
	}
	unknown, _ := out["unreported"].(map[string]any)["unknown_version_reports"].([]any)
	if len(unknown) != 1 || unknown[0] != "r-legacy" {
		t.Fatalf("unknown version reports = %v, want [r-legacy]", unknown)
	}

	writeReportFixture(t, s.CaseRoot, "r-v2", report.StatusReady, findingsCitingVersion(fact.ID, 2), true)
	out = precheck(t, mux)
	if total, items := unreportedOf(t, out); total != 0 {
		t.Fatalf("a v2 report must cover the corrected fact, got %v/%v", total, items)
	}
	if cited := citedOf(t, out); cited != 1 {
		t.Fatalf("cited = %v, want the corrected assertion covered by the v2 report", cited)
	}
}

func TestReportPrecheckDoesNotCountCitationsFromUnvalidatedReports(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	cited := addVerifyFact(t, st, "vuln")
	writeReportFixture(t, s.CaseRoot, "r-incomplete", report.StatusIncomplete, findingsCiting(cited.ID), true)
	writeReportFixture(t, s.CaseRoot, "r-draft", report.StatusDraft, findingsCiting(cited.ID), true)

	out := precheck(t, mux)
	total, items := unreportedOf(t, out)
	if total != 1 || len(items) != 1 || items[0]["fact"] != cited.ID {
		t.Fatalf("unreported = %v/%v, want only %s", total, items, cited.ID)
	}
	if citedCount := citedOf(t, out); citedCount != 0 {
		t.Fatalf("cited = %v, want non-ready reports to cover nothing", citedCount)
	}
	raw := out["unreported"].(map[string]any)
	uncounted, _ := raw["uncounted"].([]any)
	if len(uncounted) != 2 || uncounted[0] != "r-draft" || uncounted[1] != "r-incomplete" {
		t.Fatalf("uncounted = %v, want the two non-ready reports", uncounted)
	}
	if unreadable, _ := raw["unreadable"].([]any); len(unreadable) != 0 {
		t.Fatalf("unreadable = %v, want none", unreadable)
	}
}

func TestReportPrecheckIsNotOnTheAgentAPI(t *testing.T) {
	f := newAgentFixture(t)
	rec := f.call(t, f.srcID, http.MethodGet, "/api/reports/precheck", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("agent precheck = %d %s, want 404", rec.Code, rec.Body.String())
	}
}

func TestReportPrecheckCapsTheUnreportedList(t *testing.T) {
	_, st, mux := newBatchServer(t, &batchExec{})
	for i := 0; i < unreportedLimit+1; i++ {
		addVerifyFact(t, st, "vuln")
	}
	out := precheck(t, mux)
	total, items := unreportedOf(t, out)
	if total != float64(unreportedLimit+1) {
		t.Fatalf("unreported total = %v, want %d", total, unreportedLimit+1)
	}
	if len(items) != unreportedLimit {
		t.Fatalf("unreported items = %d, want cap %d", len(items), unreportedLimit)
	}
	raw := out["unreported"].(map[string]any)
	if raw["limit"] != float64(unreportedLimit) {
		t.Fatalf("limit = %v, want %d", raw["limit"], unreportedLimit)
	}
	if _, ok := raw["items"]; !ok {
		t.Fatal(fmt.Sprint("projection must carry items: ", raw))
	}
}

func TestReportPrecheckReportsZeroFindingMaterialAvailability(t *testing.T) {
	s, st, mux := newBatchServer(t, &batchExec{})
	body := []byte("package main\nfunc main() {}\n")
	if err := os.MkdirAll(filepath.Join(s.CaseRoot, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.CaseRoot, "in_1", "main.go"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/main.go", Name: "main.go",
		Digest: hex.EncodeToString(sum[:]), Size: int64(len(body)),
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "source", Title: "入口函数为空",
		Summary: "main.go 的 main 函数体为空", ClaimForm: model.ClaimFormObservation,
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := precheck(t, mux)
	if out["can_generate"] != true || out["block_code"] != "" {
		t.Fatalf("precheck with a verifiable source = %v, want can_generate", out)
	}
	material, _ := out["material"].(map[string]any)
	if material["findings"] != float64(0) || material["basis"] != float64(1) || material["clues"] != float64(0) ||
		material["finding_candidates"] != float64(0) || material["basis_eligible"] != float64(1) || material["total"] != float64(1) {
		t.Fatalf("material = %v, want zero findings and one basis", material)
	}
	if gaps, _ := out["gaps"].([]any); len(gaps) != 0 {
		t.Fatalf("gaps = %v, want none for eligible basis", gaps)
	}

	clue, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "只有地址的线索",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://example.test/admin"}}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	out = precheck(t, mux)
	if out["can_generate"] != true {
		t.Fatalf("an unverified clue alongside a valid basis must not block generation: %v", out)
	}
	material, _ = out["material"].(map[string]any)
	if material["clues"] != float64(1) || material["finding_candidates"] != float64(1) || material["basis"] != float64(1) {
		t.Fatalf("material with clue = %v", material)
	}
	gaps, _ := out["gaps"].([]any)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %v, want the unverified clue", gaps)
	}
	gap, _ := gaps[0].(map[string]any)
	if gap["fact"] != clue.ID || gap["kind"] != "vuln" || gap["state"] == "" || gap["code"] == "" || gap["reason"] == "" {
		t.Fatalf("clue gap = %v, want fact/kind/state/code/reason", gap)
	}

	if err := os.Remove(filepath.Join(s.CaseRoot, "in_1", "main.go")); err != nil {
		t.Fatal(err)
	}
	out = precheck(t, mux)
	if out["can_generate"] != false || out["block_code"] != "evidence_missing" {
		t.Fatalf("precheck with missing original = %v, want evidence_missing", out)
	}
	if reason, _ := out["blocked_reason"].(string); !strings.Contains(reason, "原件不在") || !strings.Contains(reason, source.ID) {
		t.Fatalf("blocked_reason = %q, want the missing original gap", reason)
	}
	raw := evidencePrecheckOf(t, mux)
	if rows := evidenceRows(t, raw, "missing"); len(rows) != 1 || rows[0]["evidence"] != ev.ID {
		t.Fatalf("evidence precheck missing = %v, want evidence %s", rows, ev.ID)
	}
}
