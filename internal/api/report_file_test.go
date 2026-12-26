package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/report"
)

func writeReportDir(t *testing.T, root, id string, meta report.Meta, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, report.Dir, id)
	meta.ID = id
	for rel, body := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if meta.Status == report.StatusReady {
		digest, err := report.DeliveryDigest(dir)
		if err != nil {
			t.Fatal(err)
		}
		meta.DeliveryDigest = digest
	}
	b, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report.MetaFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReportFileSandboxesBrowserDocuments(t *testing.T) {
	root := t.TempDir()
	writeReportDir(t, root, "rep_1", report.Meta{Status: report.StatusReady, SourceDigest: "fixture", ScopeDigest: report.ScopeDigest("")}, map[string]string{
		"index.md":              "# 报告\n\n- 结论\n",
		"evidence/capture.html": "<script>alert(document.cookie)</script>",
		"evidence/icon.svg":     "<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>",
		"evidence/raw.txt":      "plain text",
	})
	s := New(nil, nil, t.TempDir(), root)
	serve := func(id, rel string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/reports/"+id+"/file", nil)
		req.SetPathValue("id", id)
		if rel != "" {
			q := req.URL.Query()
			q.Set("path", rel)
			req.URL.RawQuery = q.Encode()
		}
		rec := httptest.NewRecorder()
		s.serveReportFile(rec, req)
		return rec
	}

	for _, test := range []struct {
		path string
		want string
	}{
		{"evidence/capture.html", "text/html"},
		{"evidence/icon.svg", "image/svg+xml"},
	} {
		res := serve("rep_1", test.path)
		if res.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", test.path, res.Code, res.Body.String())
		}
		if got := res.Header().Get("Content-Type"); got != test.want {
			t.Errorf("%s Content-Type = %q, want %q", test.path, got, test.want)
		}
		if got := res.Header().Get("Content-Security-Policy"); got != "sandbox" {
			t.Errorf("%s CSP = %q, want sandbox (the bytes are attacker-influenced)", test.path, got)
		}
		if got := res.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s nosniff = %q", test.path, got)
		}
	}

	for _, rel := range []string{"index.md", ""} {
		res := serve("rep_1", rel)
		if res.Code != http.StatusOK {
			t.Fatalf("markdown %q = %d %s", rel, res.Code, res.Body.String())
		}
		if got := res.Header().Get("Content-Type"); got != "text/markdown; charset=utf-8" {
			t.Errorf("markdown %q = %q", rel, got)
		}
	}

	res := serve("rep_1", "evidence/raw.txt")
	if res.Code != http.StatusOK {
		t.Fatalf("text = %d", res.Code)
	}
	if got := res.Header().Get("Content-Security-Policy"); got != "" {
		t.Errorf("plain text unexpectedly sandboxed: %q", got)
	}
	if got := res.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("plain text nosniff = %q", got)
	}
}

func TestReportFileRefusesReportsThatFailedTheirChecks(t *testing.T) {
	root := t.TempDir()
	failed := report.Meta{
		Status: report.StatusIncomplete,
		Checks: []report.Check{{Rule: "fact_exists", Detail: "f_bogus"}, {Rule: "evidence_inside", OK: true}},
	}
	writeReportDir(t, root, "r-bad", failed, map[string]string{
		"index.md":      "# 报告\n\n这条结论是编的\n",
		"findings.json": `[{"fact":"f_bogus","fact_claim_version":1,"title":"x","description":"d","reproduction":"r"}]`,
		"checks.json":   `[{"rule":"fact_exists","ok":false}]`,
	})
	writeReportDir(t, root, "r-draft", report.Meta{Status: report.StatusDraft}, map[string]string{
		"index.md": "# 半截\n",
	})
	s := New(nil, nil, t.TempDir(), root)
	serve := func(id, rel string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/reports/"+id+"/file", nil)
		req.SetPathValue("id", id)
		if rel != "" {
			q := req.URL.Query()
			q.Set("path", rel)
			req.URL.RawQuery = q.Encode()
		}
		rec := httptest.NewRecorder()
		s.serveReportFile(rec, req)
		return rec
	}

	for _, rel := range []string{"index.md", "", "findings.json", "snapshot.json"} {
		res := serve("r-bad", rel)
		if res.Code != http.StatusConflict {
			t.Fatalf("incomplete %q = %d %s, want 409", rel, res.Code, res.Body.String())
		}
		if !strings.Contains(res.Body.String(), "fact_exists") {
			t.Fatalf("refusal must name the failed rule, got %s", res.Body.String())
		}
	}
	if res := serve("r-bad", "checks.json"); res.Code != http.StatusOK {
		t.Fatalf("checks.json = %d %s, want 200", res.Code, res.Body.String())
	}

	for _, rel := range []string{"index.md", ""} {
		res := serve("r-draft", rel)
		if res.Code != http.StatusConflict {
			t.Fatalf("draft %q = %d, want 409", rel, res.Code)
		}
		if strings.Contains(res.Body.String(), "checks.json") {
			t.Fatalf("draft refusal must not promise checks.json: %s", res.Body.String())
		}
	}

	dir := filepath.Join(root, report.Dir, "r-nometa")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.md"), []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/reports/r-nometa/file", nil)
	req.SetPathValue("id", "r-nometa")
	rec := httptest.NewRecorder()
	s.serveReportFile(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("missing report.json = %d %s, want 409", rec.Code, rec.Body.String())
	}
}

func TestReportFileRefusesStaleReport(t *testing.T) {
	s, st, _ := newBatchServer(t, &batchExec{})
	addVerifyFact(t, st, "vuln")
	writeReportDir(t, s.CaseRoot, "r-stale", report.Meta{
		Status:       report.StatusReady,
		ScopeDigest:  report.ScopeDigest(s.ReportScope()),
		SourceDigest: "digest-of-an-older-ledger",
	}, map[string]string{
		"index.md":    "# 报告\n\n按旧账本写的\n",
		"checks.json": "[]",
	})
	serve := func(rel string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/reports/r-stale/file", nil)
		req.SetPathValue("id", "r-stale")
		if rel != "" {
			q := req.URL.Query()
			q.Set("path", rel)
			req.URL.RawQuery = q.Encode()
		}
		rec := httptest.NewRecorder()
		s.serveReportFile(rec, req)
		return rec
	}

	res := serve("")
	if res.Code != http.StatusConflict {
		t.Fatalf("stale index = %d %s, want 409", res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), "stale") {
		t.Fatalf("refusal must say why, got %s", res.Body.String())
	}
	if res := serve("checks.json"); res.Code != http.StatusOK {
		t.Fatalf("stale checks.json = %d, want 200", res.Code)
	}

	writeReportDir(t, s.CaseRoot, "r-stale", report.Meta{
		Status:       report.StatusReady,
		ScopeDigest:  report.ScopeDigest(s.ReportScope()),
		SourceDigest: s.contentDigest(),
	}, map[string]string{
		"index.md":    "# 报告\n",
		"checks.json": "[]",
	})
	if res := serve(""); res.Code != http.StatusOK {
		t.Fatalf("fresh index = %d %s, want 200", res.Code, res.Body.String())
	}
}

func TestReportFileBecomesStaleAfterConstraintsChange(t *testing.T) {
	s, _ := newBindingServer(t)
	s.SetProjectSettings("Starting point", "Old constraints")
	writeReportDir(t, s.CaseRoot, "r-scope", report.Meta{
		Status: report.StatusReady, SourceDigest: s.contentDigest(), ScopeDigest: report.ScopeDigest(s.ReportScope()),
	}, map[string]string{"index.md": "# Previous constraints"})
	writeReportDir(t, s.CaseRoot, "r-missing-scope", report.Meta{
		Status: report.StatusReady, SourceDigest: s.contentDigest(),
	}, map[string]string{"index.md": "# Previous constraints"})
	if rec := call(t, s, http.MethodGet, "/api/reports/r-scope/file", nil); rec.Code != http.StatusOK {
		t.Fatalf("initial report = %d %s", rec.Code, rec.Body.String())
	}
	rec := call(t, s, http.MethodPut, "/api/documents/constraints", map[string]any{"text": "New constraints", "revision": 0})
	if rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/reports", "/api/reports/r-scope"} {
		got := call(t, s, http.MethodGet, path, nil)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"status":"stale"`) {
			t.Fatalf("%s = %d %s", path, got.Code, got.Body.String())
		}
	}
	if got := call(t, s, http.MethodGet, "/api/reports/r-scope/file", nil); got.Code != http.StatusConflict {
		t.Fatalf("stale scope file = %d %s", got.Code, got.Body.String())
	}
	if got := call(t, s, http.MethodGet, "/api/reports/r-missing-scope/file", nil); got.Code != http.StatusConflict {
		t.Fatalf("report without a scope digest was served: %d %s", got.Code, got.Body.String())
	}
}
