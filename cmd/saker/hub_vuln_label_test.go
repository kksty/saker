package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/vulnlib"
)

func setupLabeledProject(t *testing.T) (*hub, *project.Project, *vulnlib.Library) {
	t.Helper()
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}
	return h, p, lib
}

func TestVulnLabelSurvivesBackfillAndRedeclaration(t *testing.T) {
	h, p, _ := setupLabeledProject(t)
	h.recordVuln(p, model.Fact{
		ID: "f_1", Kind: "vuln", Title: "越权读订单", Severity: model.SeverityCritical,
	}, nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label",
		strings.NewReader(`{"ids":["f_1"],"label":"confirmed","project":"p_1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("label POST = %d %s", rec.Code, rec.Body.String())
	}
	var res vulnlib.LabelResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.Changed != 1 || len(res.Labeled) != 1 || res.Labeled[0].LabeledAt.IsZero() {
		t.Fatalf("label result = %+v err=%v", res, err)
	}
	labeledAt := res.Labeled[0].LabeledAt

	h.backfill(p)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns?label=confirmed", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var page vulnlib.ListPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Matched != 1 || len(page.Vulns) != 1 || page.Vulns[0].SourceID != "f_1" {
		t.Fatalf("labeled page = %+v", page)
	}
	if page.Vulns[0].Label != vulnlib.LabelConfirmed || !page.Vulns[0].LabeledAt.Equal(labeledAt) {
		t.Fatalf("entry after backfill = %+v, want label=%q labeled_at=%v", page.Vulns[0], vulnlib.LabelConfirmed, labeledAt)
	}

	h.recordVuln(p, model.Fact{
		ID: "f_1", Kind: "vuln", Title: "越权读任意订单", Severity: model.SeverityCritical,
	}, nil)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list after re-declaration = %d", rec.Code)
	}
	page = vulnlib.ListPage{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Vulns) != 1 || page.Vulns[0].Title != "越权读任意订单" {
		t.Fatalf("re-declared entry = %+v, want new title", page.Vulns)
	}
	if page.Vulns[0].Label != vulnlib.LabelConfirmed || !page.Vulns[0].LabeledAt.Equal(labeledAt) {
		t.Fatalf("label moved on re-declaration: %+v", page.Vulns[0])
	}
}

func TestVulnRoutesThroughHubShape(t *testing.T) {
	h, p, _ := setupLabeledProject(t)
	for _, title := range []string{"SQL 注入", "弱口令", "XSS"} {
		h.recordVuln(p, model.Fact{ID: "f_" + title, Kind: "vuln", Title: title}, nil)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns?label=pending&page_size=2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("page = %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Vulns   []vulnlib.Entry `json:"vulns"`
		Matched int             `json:"matched"`
		ByLabel map[string]int  `json:"by_label"`
		Page    int             `json:"page"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Matched != 3 || page.Page != 1 || len(page.Vulns) != 2 {
		t.Fatalf("pending page = Matched:%d Page:%d len:%d", page.Matched, page.Page, len(page.Vulns))
	}
	if page.ByLabel[vulnlib.LabelPending] != 3 || page.ByLabel[vulnlib.LabelConfirmed] != 0 {
		t.Fatalf("by_label = %+v", page.ByLabel)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns/export?format=csv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("export Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("export Content-Disposition = %q", cd)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\xef\xbb\xbf")) {
		t.Fatal("export body missing UTF-8 BOM")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label",
		strings.NewReader(`{"ids":["gv_missing"],"label":"confirmed"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Code       string   `json:"code"`
		UnknownIDs []string `json:"unknown_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody.Code != "vuln_not_found" || len(errBody.UnknownIDs) != 1 || errBody.UnknownIDs[0] != "gv_missing" {
		t.Fatalf("404 body = %+v", errBody)
	}
}

func TestDeleteProjectPreservesLabeledVulnEntries(t *testing.T) {
	mgr, err := project.OpenPooled(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("disposable", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	lib, err := vulnlib.Open(filepath.Join(t.TempDir(), "vulns"))
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{mgr: mgr, vulns: lib}
	h.recordVuln(p, model.Fact{ID: "f_1", Kind: "vuln", Title: "命令注入"}, nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label",
		strings.NewReader(`{"ids":["f_1"],"label":"risk_accepted","project":"`+p.ID+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("label POST = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.deleteProject(rec, httptest.NewRequest(http.MethodDelete, "/api/projects/"+p.ID+"?confirm="+p.ID, nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vulns", nil))
	var page vulnlib.ListPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Vulns) != 1 || !page.Vulns[0].Orphaned {
		t.Fatalf("entries after delete = %+v", page.Vulns)
	}
	if page.Vulns[0].Label != vulnlib.LabelRiskAccepted || page.Vulns[0].LabeledAt.IsZero() {
		t.Fatalf("labeled entry after delete = %+v", page.Vulns[0])
	}
	labeledAt := page.Vulns[0].LabeledAt

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/vulns/label",
		strings.NewReader(`{"ids":["`+page.Vulns[0].ID+`"],"label":"fixed"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("relabel = %d %s", rec.Code, rec.Body.String())
	}
	var res vulnlib.LabelResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.Changed != 1 {
		t.Fatalf("relabel result = %+v err=%v", res, err)
	}
	if lib.List("", "", 0)[0].Label != vulnlib.LabelFixed || lib.List("", "", 0)[0].LabeledAt.Equal(labeledAt) {
		t.Fatalf("entry after relabel = %+v", lib.List("", "", 0)[0])
	}
}
