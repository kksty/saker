package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/report"
	"github.com/kksty/saker/internal/store"
)

type rhExec struct {
	run func(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error)
}

func (e *rhExec) Name() string { return "report-history-test" }

func (e *rhExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.run == nil {
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}
	return e.run(ctx, req, emit)
}

func rhDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func rhWrite(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

type rhFixture struct {
	s          *Server
	st         *store.Store
	caseRoot   string
	fact       model.Fact
	ev         model.Evidence
	proofRel   string
	proofBytes []byte
}

func newRHFixture(t *testing.T) *rhFixture {
	t.Helper()
	root := t.TempDir()
	caseRoot := filepath.Join(root, "cases")
	body := []byte("HTTP/1.1 200 OK\nid=2 can read all orders\n")
	rhWrite(t, filepath.Join(caseRoot, "in_1", "proof.txt"), body)
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt",
		Digest: rhDigest(body), Size: int64(len(body)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "/admin 越权", Summary: "普通用户可读取 /admin 的全部订单",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, root, caseRoot)
	return &rhFixture{
		s: s, st: st, caseRoot: caseRoot, fact: fact, ev: ev, proofBytes: body,
		proofRel: report.EvidenceDir + "/" + ev.ID + "-proof.txt",
	}
}

func (fx *rhFixture) writeReportFiles(t *testing.T, workDir, factID string, version uint64, evidenceRel string) {
	t.Helper()
	body := "# 报告\n\n## 范围与材料\n\n范围与已观察结果可复查。\n\n## 发现清单\n\n- " + factID + " /admin 越权\n"
	rhWrite(t, filepath.Join(workDir, report.IndexFile), []byte(body))
	rows := []report.Finding{{
		Fact: factID, FactClaimVersion: version, Title: "/admin 越权",
		Description:  "普通用户可直接读取 /admin 的全部订单",
		Reproduction: "用普通用户会话 GET /admin，返回 200 与全部订单",
		Evidence:     []string{evidenceRel},
	}}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	rhWrite(t, filepath.Join(workDir, report.Findings), raw)
}

func (fx *rhFixture) generate(t *testing.T) report.Meta {
	t.Helper()
	ex := &rhExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		fx.writeReportFiles(t, req.WorkDir, fx.fact.ID, fx.fact.ClaimVersion, fx.proofRel)
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &report.Generator{Store: fx.st, Exec: ex, CaseRoot: fx.caseRoot, Scope: fx.s.ReportScope()}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("generate report: %v", err)
	}
	if meta.Status != report.StatusReady {
		t.Fatalf("generated report status = %s, checks = %+v", meta.Status, meta.Checks)
	}
	return meta
}

func (fx *rhFixture) generateZeroFinding(t *testing.T, factIDs []string) report.Meta {
	t.Helper()
	ex := &rhExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		body := "# 源码观察报告\n\n## 范围与材料\n\n## 已观察结果\n\n## 证据与可复查性\n\n## 局限与未覆盖\n\n验收总量未知。\n\n## 发现清单\n\n本次没有可收录的发现。\n"
		rhWrite(t, filepath.Join(req.WorkDir, report.IndexFile), []byte(body))
		rhWrite(t, filepath.Join(req.WorkDir, report.Findings), []byte("[]"))
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &report.Generator{Store: fx.st, Exec: ex, CaseRoot: fx.caseRoot, Scope: fx.s.ReportScope()}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("generate zero-finding report: %v", err)
	}
	if meta.Status != report.StatusReady {
		t.Fatalf("generated report status = %s, checks = %+v", meta.Status, meta.Checks)
	}
	return meta
}

func (fx *rhFixture) history(t *testing.T, id string) report.HistoryReport {
	t.Helper()
	rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history = %d %s", rec.Code, rec.Body.String())
	}
	var h report.HistoryReport
	if err := json.Unmarshal(rec.Body.Bytes(), &h); err != nil {
		t.Fatalf("decode history: %v (%s)", err, rec.Body.String())
	}
	return h
}

func (fx *rhFixture) historyFile(t *testing.T, id, rel string) int {
	t.Helper()
	path := "/api/reports/" + id + "/history/file"
	if rel != "" {
		path += "?path=" + url.QueryEscape(rel)
	}
	return call(t, fx.s, http.MethodGet, path, nil).Code
}

func (fx *rhFixture) reportBytes(t *testing.T, id string, names ...string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(fx.caseRoot, report.Dir, id, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read frozen %s: %v", name, err)
		}
		out[name] = b
	}
	return out
}

func rhAssertFrozen(t *testing.T, before, after map[string][]byte) {
	t.Helper()
	for name, want := range before {
		if got := after[name]; string(got) != string(want) {
			t.Fatalf("history access rewrote frozen %s:\nbefore=%q\nafter=%q", name, want, got)
		}
	}
}

func rhFindChange(changes []report.CitedFactChange, fact string) (report.CitedFactChange, bool) {
	for _, c := range changes {
		if c.Fact == fact {
			return c, true
		}
	}
	return report.CitedFactChange{}, false
}

func TestReportHistoryKeepsUnrelatedIntentCurrentAndFlagsNewFindings(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID

	h := fx.history(t, id)
	if h.Status != report.StatusReady || !h.Current.Deliverable || !h.Current.Latest || !h.Current.Consistent {
		t.Fatalf("baseline history = %+v", h.Current)
	}
	if !h.History.Readable || !h.Integrity.OK || h.Integrity.Status != "ok" {
		t.Fatalf("baseline integrity/history = %+v / %+v", h.Integrity, h.History)
	}
	if code := fx.historyFile(t, id, ""); code != http.StatusOK {
		t.Fatalf("baseline history index = %d, want 200", code)
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusOK {
		t.Fatalf("baseline current index = %d %s", rec.Code, rec.Body.String())
	}

	if _, err := fx.st.CreateIntent(model.Intent{Title: "后续整理无关笔记"}); err != nil {
		t.Fatal(err)
	}
	h = fx.history(t, id)
	if h.Status != report.StatusReady || !h.Current.Deliverable || !h.Current.Latest || !h.Current.Consistent {
		t.Fatalf("after unrelated intent history = %+v (status %s)", h.Current, h.Status)
	}
	if len(h.Changes.NewFindings) != 0 || len(h.Changes.NewMaterials) != 0 || len(h.Changes.CitedFacts) != 0 {
		t.Fatalf("unrelated intent leaked into findings/changes: %+v", h.Changes)
	}
	if len(h.Changes.NewIntents) != 1 || !strings.Contains(h.Changes.NewIntents[0].Title, "后续整理") {
		t.Fatalf("unrelated intent not listed as work progress: %+v", h.Changes.NewIntents)
	}
	if code := fx.historyFile(t, id, ""); code != http.StatusOK {
		t.Fatalf("history index after unrelated intent = %d, want 200", code)
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusOK {
		t.Fatalf("current index after unrelated intent = %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Reports []struct {
			ID                string `json:"id"`
			Status            string `json:"status"`
			Latest            bool   `json:"latest"`
			HistoryAvailable  bool   `json:"history_available"`
			DeliveryAvailable bool   `json:"delivery_available"`
		} `json:"reports"`
	}
	rec := call(t, fx.s, http.MethodGet, "/api/reports", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Reports) != 1 || listed.Reports[0].ID != id || listed.Reports[0].Status != report.StatusReady ||
		!listed.Reports[0].Latest || !listed.Reports[0].HistoryAvailable || !listed.Reports[0].DeliveryAvailable {
		t.Fatalf("list after unrelated intent = %+v", listed.Reports)
	}

	newBody := []byte("HTTP/1.1 200 OK\nid=3 admin export\n")
	rhWrite(t, filepath.Join(fx.caseRoot, "in_1", "new.txt"), newBody)
	newEv, err := fx.st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/new.txt", Name: "new.txt",
		Digest: rhDigest(newBody), Size: int64(len(newBody)),
	})
	if err != nil {
		t.Fatal(err)
	}
	newFact, err := fx.st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "后来发现的导出越权", Summary: "普通用户可导出全部订单",
		EvidenceIDs: []string{newEv.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	h = fx.history(t, id)
	if h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest || h.Current.Consistent {
		t.Fatalf("after new finding current = %+v status=%s", h.Current, h.Status)
	}
	if h.Current.Reason != "new_findings" {
		t.Fatalf("current reason = %q, want new_findings (%+v)", h.Current.Reason, h.Current)
	}
	if len(h.Changes.NewFindings) != 1 || h.Changes.NewFindings[0].Fact != newFact.ID ||
		h.Changes.NewFindings[0].Status != "not_included" || !h.Changes.NewFindings[0].AffectsCurrent {
		t.Fatalf("new findings = %+v, want only %s", h.Changes.NewFindings, newFact.ID)
	}
	if len(h.Changes.CitedFacts) != 0 || len(h.Changes.NewMaterials) != 0 {
		t.Fatalf("only the new finding should be flagged: cited=%+v materials=%+v", h.Changes.CitedFacts, h.Changes.NewMaterials)
	}
	if !h.History.Readable || !h.Integrity.OK {
		t.Fatalf("stale history must stay readable: %+v %+v", h.History, h.Integrity)
	}
	histFile := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history/file", nil)
	if histFile.Code != http.StatusOK || !strings.Contains(histFile.Body.String(), "越权") {
		t.Fatalf("stale history index = %d %q, want old body", histFile.Code, histFile.Body.String())
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusConflict {
		t.Fatalf("current /file after new finding = %d %s, want 409", rec.Code, rec.Body.String())
	}
	rec = call(t, fx.s, http.MethodGet, "/api/reports/"+id, nil)
	if !strings.Contains(rec.Body.String(), `"status":"stale"`) || !strings.Contains(rec.Body.String(), `"delivery_available":false`) ||
		!strings.Contains(rec.Body.String(), `"latest":false`) || !strings.Contains(rec.Body.String(), `"history_available":true`) {
		t.Fatalf("detail after new finding = %s", rec.Body.String())
	}
}

func TestReportHistoryShowsWithdrawnCitedFactWithoutRewritingReport(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID
	before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)

	if _, err := fx.st.WithdrawFact(fx.fact.ID, "operator", "", "原始结论后来被撤回"); err != nil {
		t.Fatal(err)
	}
	h := fx.history(t, id)
	if h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest {
		t.Fatalf("withdrawn citation current = %+v status=%s", h.Current, h.Status)
	}
	if h.Current.Reason != "cited_fact_changed" || !h.History.Readable || !h.Integrity.OK {
		t.Fatalf("withdrawn citation history = %+v / %+v", h.Current, h.History)
	}
	change, ok := rhFindChange(h.Changes.CitedFacts, fx.fact.ID)
	if !ok || change.Change != "withdrawn" || !change.AffectsCurrent {
		t.Fatalf("cited_facts = %+v, want a withdrawn entry for %s", h.Changes.CitedFacts, fx.fact.ID)
	}
	if change.Old.ClaimVersion != 1 || change.Old.State != "active" || change.New.State != "withdrawn" ||
		!strings.Contains(change.New.Reason, "撤回") || !strings.Contains(change.Detail, "撤回") {
		t.Fatalf("withdrawn old/new = %+v", change)
	}
	if len(h.Changes.NewFindings) != 0 {
		t.Fatalf("withdrawal must not be reported as a new finding: %+v", h.Changes.NewFindings)
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history/file", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "越权") {
		t.Fatalf("history file after withdrawal = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusConflict {
		t.Fatalf("current file after withdrawal = %d, want 409", rec.Code)
	}
	rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
}

func TestReportHistoryShowsCorrectedAssertionAndChangedOriginal(t *testing.T) {
	t.Run("cited assertion corrected", func(t *testing.T) {
		fx := newRHFixture(t)
		meta := fx.generate(t)
		id := meta.ID
		before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)
		if _, err := fx.st.UpdateFact(fx.fact.ID, func(f *model.Fact) {
			f.Summary = "更正：管理员也可读取 /admin"
		}); err != nil {
			t.Fatal(err)
		}
		h := fx.history(t, id)
		change, ok := rhFindChange(h.Changes.CitedFacts, fx.fact.ID)
		if !ok || change.Change != "corrected" || change.Old.ClaimVersion != 1 || change.New.ClaimVersion != 2 ||
			!change.AffectsCurrent {
			t.Fatalf("corrected cited fact = %+v (all %+v)", change, h.Changes.CitedFacts)
		}
		if h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest || !h.History.Readable {
			t.Fatalf("corrected current/history = %+v / %+v", h.Current, h.History)
		}
		if h.Current.Reason != "cited_fact_changed" {
			t.Fatalf("current reason = %q, want cited_fact_changed", h.Current.Reason)
		}
		if code := fx.historyFile(t, id, ""); code != http.StatusOK {
			t.Fatalf("history file after correction = %d, want 200", code)
		}
		if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusConflict {
			t.Fatalf("current file after correction = %d, want 409", rec.Code)
		}
		rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
	})

	t.Run("original bytes changed in place", func(t *testing.T) {
		fx := newRHFixture(t)
		meta := fx.generate(t)
		id := meta.ID
		before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)
		if err := os.WriteFile(filepath.Join(fx.caseRoot, "in_1", "proof.txt"), []byte("tampered proof bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := fx.history(t, id)
		change, ok := rhFindChange(h.Changes.CitedFacts, fx.fact.ID)
		if !ok || change.Change != "original_changed" || !strings.Contains(change.Detail, "原件") {
			t.Fatalf("changed original cited fact = %+v", change)
		}
		if h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest {
			t.Fatalf("changed original current = %+v", h.Current)
		}
		found := false
		for _, code := range h.Current.Reasons {
			if code == "original_changed" {
				found = true
			}
		}
		if !found {
			t.Fatalf("current reasons = %v, want original_changed", h.Current.Reasons)
		}
		if !h.History.Readable || !h.Integrity.OK {
			t.Fatalf("delivery copy is intact, history should stay readable: %+v / %+v", h.History, h.Integrity)
		}
		if code := fx.historyFile(t, id, ""); code != http.StatusOK {
			t.Fatalf("history file after original change = %d, want 200", code)
		}
		if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); rec.Code != http.StatusConflict {
			t.Fatalf("current file after original change = %d, want 409", rec.Code)
		}
		rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
	})
}

func TestReportHistoryShowsVersionUnknownForLegacyFindings(t *testing.T) {
	fx := newRHFixture(t)
	id := "rp_legacy"
	files := map[string]string{
		"index.md":      "# 旧报告\n\n引用旧断言，但发现清单没有记录版本。\n",
		"snapshot.json": "",
		"checks.json":   "[]",
	}
	snap := map[string]any{
		"facts": []map[string]any{{
			"id": fx.fact.ID, "kind": "vuln", "claim_version": 1,
			"title": fx.fact.Title, "summary": fx.fact.Summary, "role": "finding",
			"evidence":         []string{fx.proofRel},
			"evidence_digests": map[string]string{fx.proofRel: fx.ev.Digest},
		}},
		"goals": []any{},
	}
	rawSnap, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	files["snapshot.json"] = string(rawSnap)
	files[report.Findings] = fmt.Sprintf(
		`[{"fact":%q,"title":"越权","description":"d","reproduction":"r","evidence":[%q]}]`,
		fx.fact.ID, fx.proofRel)
	files[fx.proofRel] = string(fx.proofBytes)
	writeReportDir(t, fx.caseRoot, id, report.Meta{
		Status: report.StatusReady, SourceDigest: "legacy-source", ScopeDigest: report.ScopeDigest(fx.s.ReportScope()),
	}, files)
	before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)

	h := fx.history(t, id)
	if h.Status != report.StatusReady || !h.Current.Deliverable {
		t.Fatalf("legacy report should stay readable as current delivery: %+v status=%s", h.Current, h.Status)
	}
	if h.Current.Latest || h.Current.Consistent {
		t.Fatalf("missing version basis must not claim consistency with current ledger: %+v", h.Current)
	}
	found := false
	for _, u := range h.Changes.Unknown {
		if u.Code == "version_unknown" && u.Fact == fx.fact.ID && strings.TrimSpace(u.Detail) != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown = %+v, want version_unknown for %s", h.Changes.Unknown, fx.fact.ID)
	}
	if !h.History.Readable || !h.Integrity.OK {
		t.Fatalf("legacy report history = %+v / %+v", h.History, h.Integrity)
	}
	if code := fx.historyFile(t, id, ""); code != http.StatusOK {
		t.Fatalf("legacy history file = %d, want 200", code)
	}
	rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
}

func TestReportHistoryReportsDamagedDeliveryAndRefusesContent(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID
	before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)

	copyPath := filepath.Join(fx.caseRoot, report.Dir, id, filepath.FromSlash(fx.proofRel))
	if err := os.WriteFile(copyPath, []byte("HTTP/1.1 404 OK\nid=2 cannot read orders\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("damaged history assessment = %d %s, want 200 with diagnosis", rec.Code, rec.Body.String())
	}
	var h report.HistoryReport
	if err := json.Unmarshal(rec.Body.Bytes(), &h); err != nil {
		t.Fatal(err)
	}
	if h.Integrity.OK || h.Integrity.Status != "modified" {
		t.Fatalf("damaged integrity = %+v, want modified", h.Integrity)
	}
	if h.Integrity.Delivery.OK || h.Integrity.Delivery.Expected == h.Integrity.Delivery.Actual ||
		h.Integrity.Delivery.Expected == "" || h.Integrity.Delivery.Actual == "" {
		t.Fatalf("delivery diagnostic = %+v, want a mismatch with both digests", h.Integrity.Delivery)
	}
	evDamaged := false
	for _, ev := range h.Integrity.Evidence {
		if ev.Path == fx.proofRel && ev.State == "modified" && ev.ActualDigest != "" {
			evDamaged = true
		}
	}
	if !evDamaged {
		t.Fatalf("evidence integrity = %+v, want modified %s", h.Integrity.Evidence, fx.proofRel)
	}
	if len(h.Integrity.Issues) == 0 {
		t.Fatal("damaged report must show integrity issues")
	}
	if h.History.Readable || h.History.Reason != "delivery_integrity" {
		t.Fatalf("damaged history access = %+v, want unreadable delivery_integrity", h.History)
	}
	if h.Status != report.StatusIncomplete || h.Current.Deliverable || h.Current.Latest || h.Current.State != report.StatusIncomplete {
		t.Fatalf("damaged current = %+v status=%s", h.Current, h.Status)
	}
	for _, rel := range []string{"", fx.proofRel, report.Findings} {
		path := "/api/reports/" + id + "/history/file"
		if rel != "" {
			path += "?path=" + url.QueryEscape(rel)
		}
		got := call(t, fx.s, http.MethodGet, path, nil)
		if got.Code != http.StatusConflict {
			t.Fatalf("damaged history file %q = %d %s, want 409", rel, got.Code, got.Body.String())
		}
		if !strings.Contains(got.Body.String(), "历史正文不可读") || !strings.Contains(got.Body.String(), "完整性") {
			t.Fatalf("damaged history refusal should point at integrity diagnosis: %s", got.Body.String())
		}
	}
	if got := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); got.Code != http.StatusConflict {
		t.Fatalf("damaged current /file = %d, want 409", got.Code)
	}
	rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
}

func TestReportHistoryShowsScopeChangeAndKeepsHistoryReadable(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID
	before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)
	if _, err := fx.st.SaveDocument(0, store.DocumentConstraints, "新的内置约束：只检查本地证据", "operator"); err != nil {
		t.Fatal(err)
	}
	h := fx.history(t, id)
	if !h.Changes.Scope.Changed || !h.Changes.Scope.AffectsCurrent || strings.TrimSpace(h.Changes.Scope.Detail) == "" {
		t.Fatalf("scope change = %+v", h.Changes.Scope)
	}
	if h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest || h.Current.Reason != "scope_changed" {
		t.Fatalf("scope-changed current = %+v status=%s", h.Current, h.Status)
	}
	if !h.History.Readable {
		t.Fatalf("scope change must not make history unreadable: %+v", h.History)
	}
	if code := fx.historyFile(t, id, ""); code != http.StatusOK {
		t.Fatalf("history file after scope change = %d, want 200", code)
	}
	if got := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/file", nil); got.Code != http.StatusConflict {
		t.Fatalf("current file after scope change = %d, want 409", got.Code)
	}
	rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
}

func TestReportHistoryShowsDirectAndIndirectPremiseChanges(t *testing.T) {
	root := t.TempDir()
	caseRoot := filepath.Join(root, "cases")
	body := []byte("package main\nfunc main() {}\n")
	rhWrite(t, filepath.Join(caseRoot, "in_1", "main.go"), body)
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/main.go", Name: "main.go",
		Digest: rhDigest(body), Size: int64(len(body)),
	})
	if err != nil {
		t.Fatal(err)
	}
	addSource := func(title string, premises []model.Premise) model.Fact {
		t.Helper()
		f, err := st.AddFact(model.Fact{
			IntentID: "in_1", Kind: "source", Title: title, Summary: title + " v1",
			EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
			Premises: premises, PremisesRecorded: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	a := addSource("基础观察 A", []model.Premise{})
	c := addSource("另一种观察 C", []model.Premise{})
	d := addSource("依赖 A 的 D", []model.Premise{{FactID: a.ID, ClaimVersion: a.ClaimVersion}})
	e := addSource("只引用 C 的 E", []model.Premise{{FactID: c.ID, ClaimVersion: c.ClaimVersion}})
	f := addSource("引用 D 的 F", []model.Premise{{FactID: d.ID, ClaimVersion: d.ClaimVersion}})
	s := New(st, nil, root, caseRoot)
	ex := &rhExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		rhWrite(t, filepath.Join(req.WorkDir, report.IndexFile), []byte("# 报告\n\n## 范围与材料\n\n## 已观察结果\n\n## 局限与未覆盖\n\n## 发现清单\n\n本次没有可收录的发现。\n"))
		rhWrite(t, filepath.Join(req.WorkDir, report.Findings), []byte("[]"))
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &report.Generator{Store: st, Exec: ex, CaseRoot: caseRoot, Scope: s.ReportScope()}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("generate basis report: %v", err)
	}
	if meta.Status != report.StatusReady {
		t.Fatalf("basis report status = %s, checks = %+v", meta.Status, meta.Checks)
	}
	fx := &rhFixture{s: s, st: st, caseRoot: caseRoot}
	id := meta.ID
	before := fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot)

	if _, err := st.UpdateFact(a.ID, func(fact *model.Fact) { fact.Summary = "A 已更正" }); err != nil {
		t.Fatal(err)
	}
	h := fx.history(t, id)

	direct, indirect := []report.PremiseChange{}, []report.PremiseChange{}
	for _, p := range h.Changes.Premises {
		switch p.Relation {
		case "direct":
			direct = append(direct, p)
		case "indirect":
			indirect = append(indirect, p)
		}
	}
	if len(direct) != 1 || direct[0].Fact != d.ID || direct[0].PremiseFact != a.ID || direct[0].Change != "corrected" {
		t.Fatalf("direct premises = %+v, want D -> A corrected", direct)
	}
	if direct[0].PremiseClaimVersion != 1 || len(direct[0].Path) != 2 || len(direct[0].Via) != 0 || !direct[0].AffectsCurrent {
		t.Fatalf("direct premise shape = %+v", direct[0])
	}
	if len(indirect) != 1 || indirect[0].Fact != f.ID || indirect[0].PremiseFact != a.ID || indirect[0].Change != "corrected" {
		t.Fatalf("indirect premises = %+v, want F -> D -> A corrected", indirect)
	}
	if indirect[0].AffectsCurrent {
		t.Fatalf("indirect premise change must be shown for the reader without blocking current delivery: %+v", indirect[0])
	}
	if len(indirect[0].Path) != 3 || indirect[0].Path[0] != f.ID+"@1" || indirect[0].Path[1] != d.ID+"@1" ||
		indirect[0].Path[2] != a.ID+"@1" || len(indirect[0].Via) != 1 || indirect[0].Via[0] != d.ID {
		t.Fatalf("indirect premise path = %+v", indirect[0])
	}
	for _, p := range h.Changes.Premises {
		if p.Fact == e.ID || p.PremiseFact == e.ID {
			t.Fatalf("E only references C and must not be listed as affected: %+v", p)
		}
	}
	hasPremiseCode := false
	for _, code := range h.Current.Reasons {
		if code == "premises_changed" {
			hasPremiseCode = true
		}
	}
	if !hasPremiseCode || h.Status != report.StatusStale || h.Current.Deliverable || h.Current.Latest {
		t.Fatalf("premise-changed current = %+v status=%s", h.Current, h.Status)
	}
	if !h.History.Readable || !h.Integrity.OK {
		t.Fatalf("premise change must keep intact history readable: %+v / %+v", h.History, h.Integrity)
	}
	if code := fx.historyFile(t, id, ""); code != http.StatusOK {
		t.Fatalf("history file after premise change = %d, want 200", code)
	}
	rhAssertFrozen(t, before, fx.reportBytes(t, id, report.MetaFile, report.IndexFile, report.Findings, report.Snapshot))
}

func TestReportHistoryShowsReviewOpinionAdded(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID
	if _, err := fx.st.ReviewFact(model.Review{FactID: fx.fact.ID, Verdict: "pass", Notes: "后来补充核验", VerifierRun: "run-later"}); err != nil {
		t.Fatal(err)
	}
	h := fx.history(t, id)
	if len(h.Changes.ReviewUpdates) != 1 {
		t.Fatalf("review updates = %+v, want one added opinion", h.Changes.ReviewUpdates)
	}
	up := h.Changes.ReviewUpdates[0]
	if up.Fact != fx.fact.ID || up.ClaimVersion != 1 || up.Change != "added" || up.New == nil || up.Old != nil ||
		up.AffectsCurrent || !strings.Contains(up.Detail, "核验") {
		t.Fatalf("review update = %+v", up)
	}
	if len(h.Changes.CitedFacts) != 0 || h.Status != report.StatusReady || !h.Current.Deliverable || !h.Current.Latest {
		t.Fatalf("review update changed report basis: cited=%+v current=%+v status=%s", h.Changes.CitedFacts, h.Current, h.Status)
	}
}

func TestReportHistoryKeepsCurrentDeliveryWhenOnlyIndirectPremiseChanged(t *testing.T) {
	root := t.TempDir()
	caseRoot := filepath.Join(root, "cases")
	body := []byte("package main\nfunc main() {}\n")
	rhWrite(t, filepath.Join(caseRoot, "in_1", "main.go"), body)
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/main.go", Name: "main.go",
		Digest: rhDigest(body), Size: int64(len(body)),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "基础观察 A", Summary: "A v1",
		EvidenceIDs: []string{ev.ID}, PremisesRecorded: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "引用 A 的 D", Summary: "D v1",
		EvidenceIDs: []string{ev.ID}, PremisesRecorded: true,
		Premises: []model.Premise{{FactID: a.ID, ClaimVersion: a.ClaimVersion}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "source", Title: "引用 D 的 F", Summary: "F v1",
		EvidenceIDs: []string{ev.ID}, PremisesRecorded: true,
		Premises: []model.Premise{{FactID: d.ID, ClaimVersion: d.ClaimVersion}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, root, caseRoot)
	ex := &rhExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		rhWrite(t, filepath.Join(req.WorkDir, report.IndexFile), []byte("# 报告\n\n## 范围与材料\n\n## 已观察结果\n\n## 局限与未覆盖\n\n## 发现清单\n\n本次没有可收录的发现。\n"))
		rhWrite(t, filepath.Join(req.WorkDir, report.Findings), []byte("[]"))
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &report.Generator{Store: st, Exec: ex, CaseRoot: caseRoot, Scope: s.ReportScope()}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("generate basis report: %v", err)
	}
	if _, err := st.UpdateFact(a.ID, func(fact *model.Fact) { fact.Summary = "A v2" }); err != nil {
		t.Fatal(err)
	}
	h := (&rhFixture{s: s, st: st, caseRoot: caseRoot}).history(t, meta.ID)
	var indirect *report.PremiseChange
	for i := range h.Changes.Premises {
		p := h.Changes.Premises[i]
		if p.Fact == f.ID && p.PremiseFact == a.ID {
			indirect = &h.Changes.Premises[i]
		}
	}
	if indirect == nil || indirect.Relation != "indirect" || indirect.AffectsCurrent {
		t.Fatalf("indirect premise change = %+v, want shown for reader without blocking", h.Changes.Premises)
	}
	if !h.Current.Deliverable || !h.Current.Latest || h.Status != report.StatusReady {
		t.Fatalf("indirect-only premise change blocked current delivery: current=%+v status=%s changes=%+v", h.Current, h.Status, h.Changes.Premises)
	}
	if !h.History.Readable || !h.Integrity.OK {
		t.Fatalf("history readability = %+v integrity=%+v", h.History, h.Integrity)
	}
}

func TestReportHistoryPathAndSurfaceBoundaries(t *testing.T) {
	fx := newRHFixture(t)
	meta := fx.generate(t)
	id := meta.ID
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history/file?path="+url.QueryEscape("../report.json"), nil); rec.Code != http.StatusForbidden {
		t.Fatalf("history path escape = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history/file?path="+url.QueryEscape("missing.md"), nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing history file = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/rp_missing/history", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing report history = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := call(t, fx.s, http.MethodGet, "/api/reports/"+id+"/history/file?path="+url.QueryEscape("evidence/../../report.json"), nil); rec.Code != http.StatusForbidden {
		t.Fatalf("nested history path escape = %d %s, want 403", rec.Code, rec.Body.String())
	}

	f := newAgentFixture(t)
	for _, path := range []string{"/api/reports/" + id + "/history", "/api/reports/" + id + "/history/file"} {
		if rec := f.call(t, f.srcID, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("agent API exposed %s = %d %s, want 404", path, rec.Code, rec.Body.String())
		}
	}
}
