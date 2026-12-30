package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
	"github.com/kksty/saker/internal/store"
)

func fixture(t *testing.T) (dir string, db fixtureDB) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC()
	fact := model.Fact{
		ID: "f_1", IntentID: "in_1", Kind: "vuln", Title: "/admin 越权", ClaimVersion: 1,
		Summary:     "普通用户可读全部订单",
		EvidenceIDs: []string{"e_1"}, CreatedAt: now,
	}
	ev := model.Evidence{ID: "e_1", URI: "in_1/admin.html", Name: "admin.html", Digest: digestOf([]byte("HTTP/1.1 200 OK"))}

	write(EvidenceDir+"/e_1-admin.html", "HTTP/1.1 200 OK")
	write(IndexFile, "# 报告\n\n### f_1 /admin 越权\n\n- 描述：普通用户可直接读取 /admin 的全部订单\n- 复现方式：用普通用户会话 GET /admin\n- 证据文件：[e_1-admin.html]("+EvidenceDir+"/e_1-admin.html)\n")

	ledger := dbWith(fact, ev)
	ledger.Reviews = []model.Review{{
		ID: "rv_1", FactID: "f_1", ClaimVersion: 1, Verdict: "pass",
		Notes: "重跑一致", VerifierRun: "run-fixture", CreatedAt: now,
	}}
	fx := fixtureDB{db: ledger}
	copied := map[string][]string{"f_1": {EvidenceDir + "/e_1-admin.html"}}
	if err := writeSnapshot(dir, ledger, copied, ""); err != nil {
		t.Fatal(err)
	}
	row := Finding{
		Fact: "f_1", FactClaimVersion: 1, Title: "/admin 越权",
		Description:  "普通用户可直接读取 /admin 的全部订单",
		Reproduction: "用普通用户会话 GET /admin，返回 200 与全部订单",
		Evidence:     []string{EvidenceDir + "/e_1-admin.html"},
		Review:       viewOf(ledger.Reviews[0]),
	}
	writeFindings(t, dir, string(mustJSON(t, []Finding{row})))
	return dir, fx
}

func fixtureReviewJSON(t *testing.T, fx fixtureDB) string {
	t.Helper()
	if len(fx.db.Reviews) == 0 {
		t.Fatal("fixture has no review to copy")
	}
	return string(mustJSON(t, viewOf(fx.db.Reviews[0])))
}

type fixtureDB struct {
	db store.DB
}

func dbWith(f model.Fact, e model.Evidence) store.DB {
	return store.DB{Facts: []model.Fact{f}, Evidence: []model.Evidence{e}}
}

func validate(t *testing.T, dir string, fx fixtureDB) map[string]Check {
	t.Helper()
	out := map[string]Check{}
	for _, c := range Validate(dir, fx.db) {
		out[c.Rule] = c
	}
	return out
}

func writeFindings(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, Findings), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePassesOnCompleteReport(t *testing.T) {
	dir, fx := fixture(t)
	checks := validate(t, dir, fx)
	if len(checks) != 11 {
		t.Fatalf("expected eleven report checks to run (nine legacy rules plus scope_materials and material_counts), got %d: %v", len(checks), checks)
	}
	for rule, c := range checks {
		if !c.OK {
			t.Errorf("rule %s failed: %s", rule, c.Detail)
		}
	}
}

func TestValidateAccountsForEveryMergedFact(t *testing.T) {
	dir, fx := fixture(t)
	fx.db.Facts = append(fx.db.Facts, model.Fact{
		ID: "f_2", Kind: "vuln", ClaimVersion: 2, EvidenceIDs: []string{"e_2"},
	})
	fx.db.Evidence = append(fx.db.Evidence, model.Evidence{ID: "e_2", Name: "sample.txt", Digest: digestOf([]byte("sample"))})
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_2-sample.txt"), []byte("sample"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(dir, fx.db, map[string][]string{
		"f_1": {EvidenceDir + "/e_1-admin.html"},
		"f_2": {EvidenceDir + "/e_2-sample.txt"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	review := fixtureReviewJSON(t, fx)
	inner := `"fact":"f_1","fact_claim_version":1,"title":"/admin 越权","description":"d","reproduction":"r",` +
		`"evidence":["` + EvidenceDir + `/e_1-admin.html"],"review":` + review
	base := `{` + inner + `}`
	merged := `{"fact":"f_2","fact_claim_version":2,"evidence":["` + EvidenceDir + `/e_2-sample.txt"]}`
	stale := `{"fact":"f_2","fact_claim_version":1,"evidence":["` + EvidenceDir + `/e_2-sample.txt"]}`
	misattributed := `{"fact":"f_2","fact_claim_version":2,"evidence":["` + EvidenceDir + `/e_1-admin.html","` + EvidenceDir + `/e_2-sample.txt"]}`
	f2row := `{"fact":"f_2","fact_claim_version":2,"title":"t","description":"d","reproduction":"r","evidence":["` + EvidenceDir + `/e_2-sample.txt"]}`
	mergedRow := `{` + inner + `,"merged":[`
	for _, tc := range []struct {
		name, rows, rule, detail string
	}{
		{"merged", `[` + mergedRow + merged + `]}]`, "", ""},
		{"omitted", `[` + base + `]`, "finding_coverage", "缺少引用 f_2"},
		{"repeated", `[` + mergedRow + merged + `]},` + f2row + `]`, "finding_coverage", "重复引用 f_2"},
		{"stale merged assertion", `[` + mergedRow + stale + `]}]`, "finding_claim_versions", "f_2"},
		{"misattributed evidence", `[` + mergedRow + misattributed + `]}]`, "evidence_inside", "f_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFindings(t, dir, tc.rows)
			for rule, check := range validate(t, dir, fx) {
				if rule == tc.rule {
					if check.OK || !strings.Contains(check.Detail, tc.detail) {
						t.Errorf("%s = %+v, want failure mentioning %q", rule, check, tc.detail)
					}
				} else if !check.OK {
					t.Errorf("unexpected failure: %+v", check)
				}
			}
		})
	}
}

func TestValidateRequiresAReportBody(t *testing.T) {
	dir, fx := fixture(t)
	if err := os.Remove(filepath.Join(dir, IndexFile)); err != nil {
		t.Fatal(err)
	}
	if check := validate(t, dir, fx)["report_body"]; check.OK {
		t.Fatal("missing body passed report validation")
	}
}

func TestValidateCatchesBrokenFindingsJSON(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, "{not json")
	c := validate(t, dir, fx)["findings_json"]
	if c.OK {
		t.Fatal("findings.json that does not parse must fail")
	}
}

func TestValidateRejectsFindingForWithdrawnFact(t *testing.T) {
	dir, fx := fixture(t)
	now := time.Now()
	fx.db.Facts[0].RetractedAt = &now
	c := validate(t, dir, fx)["fact_exists"]
	if c.OK || !strings.Contains(c.Detail, "f_1") {
		t.Fatalf("a row for a withdrawn fact must fail and name it, got %+v", c)
	}
}

func TestValidateCatchesRowForUnknownFact(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"/admin 越权",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_1-admin.html"]},
		{"fact":"f_404","fact_claim_version":1,"title":"凭空","description":"d","reproduction":"r"}]`)
	c := validate(t, dir, fx)["fact_exists"]
	if c.OK || !strings.Contains(c.Detail, "f_404") {
		t.Fatalf("a row for an unrecorded fact must fail, got %+v", c)
	}
}

func TestValidateCatchesWrongClaimVersion(t *testing.T) {
	dir, fx := fixture(t)
	base := `[{"fact":"f_1","fact_claim_version":%d,"title":"/admin 越权",
		"description":"d","reproduction":"r","evidence":["` + EvidenceDir + `/e_1-admin.html"]}]`

	writeFindings(t, dir, strings.Replace(base, "%d", "2", 1))
	c := validate(t, dir, fx)["finding_claim_versions"]
	if c.OK || !strings.Contains(c.Detail, "f_1") {
		t.Fatalf("a row at a different assertion version must fail, got %+v", c)
	}

	writeFindings(t, dir, strings.Replace(base, "%d", "0", 1))
	c = validate(t, dir, fx)["finding_claim_versions"]
	if c.OK || !strings.Contains(c.Detail, "缺少 fact_claim_version") {
		t.Fatalf("a version-unknown row must fail, got %+v", c)
	}
}

func TestValidateCatchesEvidenceEscape(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["../../etc/passwd"]}]`)
	if c := validate(t, dir, fx)["evidence_inside"]; c.OK {
		t.Fatal("evidence outside the report dir must fail")
	}
}

func TestValidateCatchesEvidenceOwnedByAnotherFact(t *testing.T) {
	dir, fx := fixture(t)
	_ = os.WriteFile(filepath.Join(dir, EvidenceDir, "e_9-admin.html"), []byte("x"), 0o644)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_9-admin.html"]}]`)
	c := validate(t, dir, fx)["evidence_inside"]
	if c.OK {
		t.Fatal("evidence belonging to another fact must fail")
	}
}

func TestValidateCatchesMissingEvidenceFile(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_1-gone.html"]}]`)
	c := validate(t, dir, fx)["evidence_inside"]
	if c.OK || !strings.Contains(c.Detail, "证据不存在") {
		t.Fatalf("a row citing a missing report file must fail, got %+v", c)
	}
}

func TestValidateCatchesOmittedEvidenceCopy(t *testing.T) {
	dir, fx := fixture(t)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Evidence = nil
	writeFindings(t, dir, string(mustJSON(t, rows)))

	checks := validate(t, dir, fx)
	c := checks["evidence_copies"]
	if c.OK || !strings.Contains(c.Detail, "f_1") || !strings.Contains(c.Detail, "漏引证据") {
		t.Fatalf("an emptied evidence list must fail and name the source+path, got %+v", c)
	}
	if c := checks["finding_fields"]; !c.OK {
		t.Fatalf("field check should not fire: %+v", c)
	}
}

func TestValidateTreatsRefsOnlySourceAsClueNotFinding(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	db := store.DB{Facts: []model.Fact{{
		ID: "f_ref", Kind: "vuln", Title: "只在线上可见", ClaimVersion: 1,
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target/admin"}},
	}}}
	if err := writeSnapshot(dir, db, map[string][]string{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte("# 报告\n\n- 只有 refs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFindings(t, dir, `[{"fact":"f_ref","fact_claim_version":1,"title":"只在线上可见",
		"description":"报告里只有引用","reproduction":"无法重放，只有当时地址"}]`)
	snap := readSnapshotFile(t, dir)
	if len(snap.Facts) != 1 || snap.Facts[0].Role != "clue" ||
		(snap.Facts[0].Code != "no_evidence" && snap.Facts[0].Code != "references_only") ||
		strings.TrimSpace(snap.Facts[0].Reason) == "" {
		t.Fatalf("refs-only fact must be frozen as a clue with its gap, got %+v", snap.Facts)
	}
	checks := validate(t, dir, fixtureDB{db: db})
	if c := checks["fact_exists"]; c.OK || !strings.Contains(c.Detail, "线索") {
		t.Fatalf("a refs-only clue must not be written into findings.json, got %+v", c)
	}

	writeFindings(t, dir, `[]`)
	checks = validate(t, dir, fixtureDB{db: db})
	if c := checks["finding_coverage"]; !c.OK {
		t.Fatalf("empty findings should cover the empty finding set, got %+v", c)
	}
	if c := checks["material_counts"]; c.OK || !strings.Contains(c.Detail, "评估依据") {
		t.Fatalf("a clue-only zero-finding report must fail material_counts, got %+v", c)
	}
}

func TestValidateRefusesSnapshotThatDroppedEvidenceAndReview(t *testing.T) {
	dir, fx := fixture(t)
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	for i := range s.Facts {
		s.Facts[i].Evidence = nil
		s.Facts[i].EvidenceDigests = nil
		s.Facts[i].EvidenceConditions = nil
		s.Facts[i].Review = nil
		s.Facts[i].ReviewGap = ""
	}
	if err := os.WriteFile(filepath.Join(dir, Snapshot), mustJSON(t, s), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Evidence = nil
	rows[0].Review = nil
	writeFindings(t, dir, string(mustJSON(t, rows)))

	checks := validate(t, dir, fx)
	if c := checks["evidence_copies"]; c.OK || !strings.Contains(c.Detail, "快照缺少证据副本") {
		t.Fatalf("a snapshot that dropped the frozen evidence must fail and name it, got %+v", c)
	}
	if c := checks["finding_reviews"]; c.OK || !strings.Contains(c.Detail, "快照丢失核验记录") {
		t.Fatalf("a snapshot that dropped the frozen review must fail and name it, got %+v", c)
	}
}

func TestValidateCatchesRewrittenReview(t *testing.T) {
	dir, fx := fixture(t)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Review.Verdict = "reject"
	rows[0].Review.Notes = "报告自己改的结论"
	writeFindings(t, dir, string(mustJSON(t, rows)))

	c := validate(t, dir, fx)["finding_reviews"]
	if c.OK || !strings.Contains(c.Detail, "f_1") || !strings.Contains(c.Detail, "判定") {
		t.Fatalf("a rewritten verdict must fail and name the field, got %+v", c)
	}
}

func TestValidateCatchesRewrittenReviewDiagnostic(t *testing.T) {
	dir, fx := fixture(t)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Review.Diagnostic = "平台说证据被改过"
	writeFindings(t, dir, string(mustJSON(t, rows)))

	c := validate(t, dir, fx)["finding_reviews"]
	if c.OK || !strings.Contains(c.Detail, "平台诊断") {
		t.Fatalf("an invented platform diagnostic must fail, got %+v", c)
	}
}

func TestValidateCatchesLostReviewRecord(t *testing.T) {
	dir, fx := fixture(t)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Review = nil
	writeFindings(t, dir, string(mustJSON(t, rows)))

	c := validate(t, dir, fx)["finding_reviews"]
	if c.OK || !strings.Contains(c.Detail, "丢失核验记录") || !strings.Contains(c.Detail, "重跑一致") {
		t.Fatalf("a missing review record must fail and show the frozen record, got %+v", c)
	}
}

func TestValidateCatchesInventedReviewRecord(t *testing.T) {
	dir, fx := fixture(t)
	fx.db.Reviews = nil
	if err := writeSnapshot(dir, fx.db, map[string][]string{"f_1": {EvidenceDir + "/e_1-admin.html"}}, ""); err != nil {
		t.Fatal(err)
	}
	c := validate(t, dir, fx)["finding_reviews"]
	if c.OK || !strings.Contains(c.Detail, "增写") {
		t.Fatalf("a review with no frozen record must fail, got %+v", c)
	}
}

func TestValidateCatchesAlteredEvidenceCopy(t *testing.T) {
	dir, fx := fixture(t)
	copyPath := filepath.Join(dir, EvidenceDir, "e_1-admin.html")
	original := []byte("HTTP/1.1 200 OK")
	if err := os.WriteFile(copyPath, []byte("HTTP/1.1 404 OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(copyPath); err != nil || st.Size() != int64(len(original)) {
		t.Fatalf("fixture did not keep the length: %v", err)
	}
	c := validate(t, dir, fx)["evidence_copies"]
	if c.OK || !strings.Contains(c.Detail, "摘要不同") || !strings.Contains(c.Detail, "e_1-admin.html") {
		t.Fatalf("an altered report copy must fail and name the file, got %+v", c)
	}
}

func TestValidateMarksUnconfirmedEvidenceCopy(t *testing.T) {
	dir, fx := fixture(t)
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	s.Facts[0].EvidenceDigests = nil
	if err := os.WriteFile(filepath.Join(dir, Snapshot), mustJSON(t, s), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.db.Evidence[0].Digest = ""
	c := validate(t, dir, fx)["evidence_copies"]
	if !c.OK {
		t.Fatalf("a missing historical digest must not fail delivery: %+v", c)
	}
	if !strings.Contains(c.Detail, "无法确认") {
		t.Fatalf("unconfirmed copy must say so, got %+v", c)
	}
}

func TestValidateRefusesSnapshotDigestThatDisagreesWithFrozenLedger(t *testing.T) {
	dir, fx := fixture(t)
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	for rel := range s.Facts[0].EvidenceDigests {
		s.Facts[0].EvidenceDigests[rel] = strings.Repeat("0", 64)
	}
	if err := os.WriteFile(filepath.Join(dir, Snapshot), mustJSON(t, s), 0o644); err != nil {
		t.Fatal(err)
	}
	c := validate(t, dir, fx)["evidence_copies"]
	if c.OK || !strings.Contains(c.Detail, "快照证据摘要与账本不符") {
		t.Fatalf("a rewritten snapshot digest must fail against the frozen ledger, got %+v", c)
	}
}

func TestValidateCatchesEmptyFindingFields(t *testing.T) {
	dir, fx := fixture(t)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Title, rows[0].Description, rows[0].Reproduction = "", "", ""
	writeFindings(t, dir, string(mustJSON(t, rows)))

	checks := validate(t, dir, fx)
	if c := checks["report_body"]; !c.OK {
		t.Fatalf("body check should still pass (index.md is non-empty): %+v", c)
	}
	c := checks["finding_fields"]
	if c.OK {
		t.Fatal("empty title/description/reproduction must fail")
	}
	for _, want := range []string{"title", "description", "reproduction"} {
		if !strings.Contains(c.Detail, want) {
			t.Fatalf("detail must name the missing field %q: %+v", want, c)
		}
	}
}

func TestSnapshotMarksReviewGapForFailedAttempt(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	db := store.DB{
		Facts: []model.Fact{{ID: "f_1", Kind: "vuln", Title: "待复核", ClaimVersion: 1}},
		Reviews: []model.Review{{
			Kind: model.ReviewKindAttempt, FactID: "f_1", ClaimVersion: 1,
			Verdict: "needs_evidence", Diagnostic: "复核运行没有给出可用判定：没写 review.json",
			VerifierRun: "run_attempt", CreatedAt: now,
		}},
	}
	if err := writeSnapshot(dir, db, map[string][]string{}, ""); err != nil {
		t.Fatal(err)
	}
	s := readSnapshotFile(t, dir)
	if s.Facts[0].Review != nil {
		t.Fatalf("an attempt was copied as a judgment: %+v", s.Facts[0].Review)
	}
	if !strings.Contains(s.Facts[0].ReviewGap, "没有有效核验记录") ||
		!strings.Contains(s.Facts[0].ReviewGap, "没写 review.json") {
		t.Fatalf("review_gap = %q, want the attempt's diagnostic", s.Facts[0].ReviewGap)
	}
}

func TestSnapshotCarriesRefsWithoutEvidence(t *testing.T) {
	dir := t.TempDir()
	db := store.DB{Facts: []model.Fact{{
		ID: "f_2", IntentID: "in_1", Kind: "vuln", Title: "只在线上",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target/admin"}},
	}}}
	if err := writeSnapshot(dir, db, map[string][]string{}, "10.0.0.0/24"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}
	if len(s.Facts) != 1 || len(s.Facts[0].Refs) != 1 {
		t.Fatalf("snapshot = %+v", s.Facts)
	}
	if got := s.Facts[0].Refs[0]; got.Scheme != model.RefURL || got.Locator != "https://target/admin" {
		t.Fatalf("ref = %+v", got)
	}
	if len(s.Facts[0].Evidence) != 0 {
		t.Fatalf("a ref must not arrive as evidence: %+v", s.Facts[0].Evidence)
	}
}

func TestSnapshotCarriesObservationConditions(t *testing.T) {
	dir := t.TempDir()
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db := store.DB{
		Facts: []model.Fact{{
			ID: "f_403", IntentID: "in_1", Kind: "vuln", Title: "匿名访问 /admin 被拒",
			Summary: "GET /admin 返回 403", ObservedAt: &seen,
			AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			ClaimForm:   model.ClaimFormObservation,
			EvidenceIDs: []string{"e_1", "e_2"},
		}},
		Evidence: []model.Evidence{
			{
				ID: "e_1", IntentID: "in_1", Name: "anon-403.txt", URI: "in_1/raw/anon-403.txt",
				Conditions: &model.EvidenceConditions{
					Auth: model.AuthAnonymous, Principal: "none",
					Request: &model.EvidenceRequest{Method: "GET", Path: "/admin"},
				},
			},
			{ID: "e_2", IntentID: "in_1", Name: "legacy.txt", URI: "in_1/raw/legacy.txt"},
		},
	}
	if err := writeSnapshot(dir, db, map[string][]string{
		"f_403": {EvidenceDir + "/e_1-anon-403.txt", EvidenceDir + "/e_2-legacy.txt"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}
	if len(s.Facts) != 1 {
		t.Fatalf("facts = %+v", s.Facts)
	}
	f := s.Facts[0]
	if f.AppliesTo == nil || f.AppliesTo.Kind != model.ScopeEndpoint || f.AppliesTo.Value != "/admin" {
		t.Fatalf("scope = %+v", f.AppliesTo)
	}
	if f.ObservedAt == nil || !f.ObservedAt.Equal(seen) {
		t.Fatalf("observed_at = %+v", f.ObservedAt)
	}
	if f.ClaimForm != model.ClaimFormObservation {
		t.Fatalf("claim_form = %q, want the declared %q", f.ClaimForm, model.ClaimFormObservation)
	}
	if !strings.Contains(string(raw), `"claim_form"`) {
		t.Fatalf("snapshot JSON lost the claim_form key: %s", raw)
	}
	c := f.EvidenceConditions[EvidenceDir+"/e_1-anon-403.txt"]
	if c == nil || c.Auth != model.AuthAnonymous || c.Request == nil || c.Request.Path != "/admin" {
		t.Fatalf("conditions = %+v", c)
	}
	if _, ok := f.EvidenceConditions[EvidenceDir+"/e_2-legacy.txt"]; ok {
		t.Fatalf("a legacy row without conditions must not be recorded as anonymous: %+v", f.EvidenceConditions)
	}
}

func TestSnapshotCarriesCurrentClaimReview(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_1", Kind: "vuln", Title: "待核验的越权", ClaimVersion: 2},
			{ID: "f_3", Kind: "vuln", Title: "已核验的注入", ClaimVersion: 1},
		},
		Reviews: []model.Review{
			{ID: "rv_new", FactID: "f_1", ClaimVersion: 2, Verdict: "needs_evidence",
				Notes: "缺少可读回显，无法判定", VerifierRun: "r_2", CreatedAt: now},
			{ID: "rv_old", FactID: "f_1", ClaimVersion: 1, Verdict: "pass",
				Notes: "旧结论", CreatedAt: now.Add(time.Hour)},
			{ID: "rv_op", FactID: "f_3", ClaimVersion: 1, Verdict: "pass",
				Notes: "操作员确认", CreatedAt: now},
		},
	}
	if err := writeSnapshot(dir, db, map[string][]string{}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}

	if len(s.Facts) != 2 {
		t.Fatalf("facts = %+v, want both reportable rows", s.Facts)
	}
	var f1, f3 *factView
	for i := range s.Facts {
		switch s.Facts[i].ID {
		case "f_1":
			f1 = &s.Facts[i]
		case "f_3":
			f3 = &s.Facts[i]
		}
	}
	if f1 == nil || f1.Review == nil || f1.Review.Verdict != "needs_evidence" ||
		f1.Review.Notes != "缺少可读回显，无法判定" || f1.Review.ClaimVersion != 2 ||
		f1.Review.By != "verifier" || f1.Review.VerifierRun != "r_2" {
		t.Fatalf("f_1 review = %+v, want the current assertion's needs_evidence record", f1)
	}
	if f3 == nil || f3.Review == nil || f3.Review.Verdict != "pass" ||
		f3.Review.By != "operator" || f3.Review.VerifierRun != "" {
		t.Fatalf("f_3 review = %+v, want the operator record", f3)
	}
}

func TestSnapshotCarriesIntegrityDiagnostic(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	db := store.DB{
		Facts: []model.Fact{{ID: "f_1", Kind: "vuln", Title: "断言的越权", ClaimVersion: 1, EvidenceIDs: []string{"e_1"}}},
		Evidence: []model.Evidence{{
			ID: "e_1", URI: "in_1/proof.html", Name: "proof.html", Digest: digestOf([]byte("proof")),
		}},
		Reviews: []model.Review{{
			FactID: "f_1", ClaimVersion: 1, Verdict: "needs_evidence",
			Diagnostic:  "宣称的证据无法通过完整性校验，本轮不做复核",
			VerifierRun: "run_integrity", CreatedAt: now,
		}},
	}
	if err := writeSnapshot(dir, db, map[string][]string{"f_1": {EvidenceDir + "/e_1-proof.html"}}, ""); err != nil {
		t.Fatal(err)
	}
	s := readSnapshotFile(t, dir)
	r := s.Facts[0].Review
	if r == nil || r.Notes != "" || !strings.Contains(r.Diagnostic, "完整性校验") {
		t.Fatalf("snapshot review = %+v, want the platform diagnostic with empty notes", r)
	}
}

func TestSnapshotRecordsFrozenEvidenceDigests(t *testing.T) {
	dir := t.TempDir()
	db := store.DB{
		Facts: []model.Fact{{ID: "f_1", Kind: "vuln", ClaimVersion: 1, EvidenceIDs: []string{"e_1"}}},
		Evidence: []model.Evidence{{
			ID: "e_1", URI: "in_1/proof.html", Name: "proof.html", Digest: digestOf([]byte("proof")),
		}},
	}
	copied := map[string][]string{"f_1": {EvidenceDir + "/e_1-proof.html"}}
	if err := writeSnapshot(dir, db, copied, ""); err != nil {
		t.Fatal(err)
	}
	s := readSnapshotFile(t, dir)
	if got := s.Facts[0].EvidenceDigests[EvidenceDir+"/e_1-proof.html"]; got != digestOf([]byte("proof")) {
		t.Fatalf("evidence digest = %q, want the frozen row digest", got)
	}
}

func TestSnapshotAttachesNoReviewOfTheSupersededClaim(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	fact := model.Fact{ID: "f_a", Kind: "vuln", ClaimVersion: 2, ClaimHash: "current"}
	db := store.DB{
		Facts:   []model.Fact{fact},
		Reviews: []model.Review{{FactID: fact.ID, ClaimVersion: 1, ClaimHash: "superseded", Verdict: "pass", CreatedAt: now}},
	}
	if err := writeSnapshot(dir, db, nil, ""); err != nil {
		t.Fatal(err)
	}
	snap := readSnapshotFile(t, dir)
	if snap.Facts[0].Review != nil {
		t.Fatalf("snapshot attached a review of the superseded claim: %+v", snap.Facts[0].Review)
	}

	db.Reviews = append(db.Reviews, model.Review{
		FactID: fact.ID, ClaimVersion: 2, ClaimHash: "current", Verdict: "pass", CreatedAt: now,
	})
	if err := writeSnapshot(dir, db, nil, ""); err != nil {
		t.Fatal(err)
	}
	snap = readSnapshotFile(t, dir)
	if snap.Facts[0].Review == nil || snap.Facts[0].Review.ClaimVersion != 2 {
		t.Fatalf("current-claim review not attached: %+v", snap.Facts[0].Review)
	}
}

func TestFindingsReadNarrowedFieldsAndIgnoreRemovedOnes(t *testing.T) {
	dir := t.TempDir()
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":3,"title":"/admin 越权",
		"description":"普通用户可读全部订单","reproduction":"普通用户会话 GET /admin",
		"evidence":["evidence/e_1-admin.html"],
		"verdict":"confirmed","severity":"critical","location":"l","preconditions":"p",
		"impact":"i","trace":"t",
		"review":{"verdict":"pass","notes":"重跑一致","claim_version":3,
			"at":"2026-01-02T03:04:05Z","by":"verifier","verifier_run":"run_1"}}]`)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Fact != "f_1" || row.FactClaimVersion != 3 || row.Title != "/admin 越权" ||
		row.Description != "普通用户可读全部订单" || row.Reproduction != "普通用户会话 GET /admin" ||
		len(row.Evidence) != 1 || row.Evidence[0] != "evidence/e_1-admin.html" {
		t.Fatalf("narrowed fields = %+v", row)
	}
	if row.Review == nil || row.Review.Verdict != "pass" || row.Review.ClaimVersion != 3 ||
		row.Review.By != "verifier" || row.Review.VerifierRun != "run_1" {
		t.Fatalf("review record = %+v", row.Review)
	}
	out, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"severity", "location", "preconditions", "impact", "trace"} {
		if strings.Contains(string(out), `"`+gone+`"`) {
			t.Fatalf("removed field %q survived the narrowed row: %s", gone, out)
		}
	}
}

func TestPreflightRefusesMissingEvidence(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{RunID: "r1", IntentID: "in_1", Name: "gone.html", URI: "in_1/gone.html", Digest: digestOf([]byte("proof"))})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: st, CaseRoot: root}
	err = g.Preflight()
	if err == nil {
		t.Fatal("preflight must refuse when an original is gone")
	}
	if !strings.Contains(err.Error(), "in_1/gone.html") || !strings.Contains(err.Error(), fact.ID) {
		t.Fatalf("error must name the file and the fact: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "gone.html"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Preflight(); err != nil {
		t.Fatalf("preflight with the file restored: %v", err)
	}
}

func TestPreflightWithoutDigestAsksForDigestRegistrationNotFileRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "legacy.txt"), []byte("legacy proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{IntentID: "in_1", Name: "legacy.txt", URI: "in_1/legacy.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "没有摘要的原件", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g := &Generator{Store: st, CaseRoot: root}
	err = g.Preflight()
	if err == nil {
		t.Fatal("preflight must refuse evidence without a registered digest")
	}
	for _, want := range []string{"没有登记摘要", "重新登记", e.URI, fact.ID} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("preflight error missing %q: %v", want, err)
		}
	}
	for _, bad := range []string{"补回文件", "原件不在"} {
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("preflight error must not ask to restore a present file: %q in %v", bad, err)
		}
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = g.copyEvidence(dir, st.Snapshot(), []model.Fact{fact})
	if err == nil {
		t.Fatal("copyEvidence must refuse evidence without a registered digest")
	}
	for _, want := range []string{"没有登记摘要", "重新登记", e.URI, fact.ID} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("copyEvidence error missing %q: %v", want, err)
		}
	}
	for _, bad := range []string{"补回文件", "原件不在"} {
		if strings.Contains(err.Error(), bad) {
			t.Fatalf("copyEvidence error must not ask to restore a present file: %q in %v", bad, err)
		}
	}
}

func TestCopyEvidenceFailsWhenAnOriginalIsGone(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{"e_1"}}
	db := store.DB{
		Facts:    []model.Fact{fact},
		Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/gone.html", Digest: digestOf([]byte("gone"))}},
	}
	g := &Generator{CaseRoot: root}
	_, err := g.copyEvidence(dir, db, []model.Fact{fact})
	if err == nil {
		t.Fatal("a missing original must fail the report")
	}
	if !strings.Contains(err.Error(), "in_1/gone.html") || !strings.Contains(err.Error(), "f_1") {
		t.Fatalf("error must name the file and the fact: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, EvidenceDir))
	if len(entries) != 0 {
		t.Fatalf("report evidence dir is not empty: %v", entries)
	}
}

func TestCopyEvidenceCopiesTheOriginal(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "a.html"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{"e_1"}}
	db := store.DB{Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/a.html", Digest: digestOf([]byte("proof"))}}}
	g := &Generator{CaseRoot: root}
	got, err := g.copyEvidence(dir, db, []model.Fact{fact})
	if err != nil {
		t.Fatal(err)
	}
	if len(got["f_1"]) != 1 || got["f_1"][0] != EvidenceDir+"/e_1-a.html" {
		t.Fatalf("copied = %v", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, EvidenceDir, "e_1-a.html")); err != nil || string(b) != "proof" {
		t.Fatalf("copy = %q err=%v", b, err)
	}
}

func TestSafePathRefusesEscape(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"../x", "../../etc/passwd", "/abs/path", ""} {
		if _, ok := SafePath(dir, rel); ok {
			t.Fatalf("SafePath(%q) must be refused", rel)
		}
	}
	if _, ok := SafePath(dir, "index.md"); !ok {
		t.Fatal("a plain relative path must be accepted")
	}
}

func TestReadMetaRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, MetaFile), []byte("{not json"), 0o644)
	if _, err := ReadMeta(dir); err == nil {
		t.Fatal("broken report.json must not parse")
	}
}

func TestReadyReportMissingAnyDigestIsIncompleteWithoutRewritingMetadata(t *testing.T) {
	dir := t.TempDir()
	digest, err := DeliveryDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, meta := range []Meta{
		{Status: StatusReady, ScopeDigest: ScopeDigest(""), SourceDigest: "source"},
		{Status: StatusReady, ScopeDigest: ScopeDigest(""), DeliveryDigest: digest},
		{Status: StatusReady, SourceDigest: "source", DeliveryDigest: digest},
	} {
		path := filepath.Join(dir, MetaFile)
		raw := mustJSON(t, meta)
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		m, err := ReadMeta(dir)
		if err != nil || m.Status != StatusIncomplete || len(m.Checks) != 1 || m.Checks[0].OK || m.Checks[0].Rule != "delivery_integrity" {
			t.Fatalf("missing digest report = %+v err = %v", m, err)
		}
		if after, err := os.ReadFile(path); err != nil || string(raw) != string(after) {
			t.Fatalf("read changed report metadata: %v", err)
		}
	}
}

func TestReadMetaMarksReadyReportTamperedAfterGenerationIncomplete(t *testing.T) {
	dir, _ := fixture(t)
	digest, err := DeliveryDigest(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta := Meta{ID: "rp_tamper", Status: StatusReady, SourceDigest: "source", ScopeDigest: ScopeDigest(""), DeliveryDigest: digest}
	if err := writeMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadMeta(dir); err != nil || got.Status != StatusReady {
		t.Fatalf("fresh report = %+v, err = %v, want ready", got, err)
	}

	copyPath := filepath.Join(dir, EvidenceDir, "e_1-admin.html")
	if err := os.WriteFile(copyPath, []byte("HTTP/1.1 404 OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusIncomplete {
		t.Fatalf("tampered evidence copy kept status %q", got.Status)
	}
	found := false
	for _, check := range got.Checks {
		if check.Rule == "delivery_integrity" && !check.OK {
			found = strings.Contains(check.Detail, "被改动")
		}
	}
	if !found {
		t.Fatalf("tampered report checks = %+v, want a failed delivery_integrity rule", got.Checks)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readSnapshotFile(t *testing.T, dir string) snapshot {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}
	return s
}

func TestBuildPromptDefersStyleToTheReportSkill(t *testing.T) {
	p := BuildPrompt(MaterialCounts{Findings: 2, FindingCandidates: 2, BasisEligible: 2, Total: 2}, "https://example.test")
	for _, want := range []string{"saker-report", Snapshot, Findings, IndexFile, EvidenceDir, "来源事实 2 条", "可收录发现 2 条", "可生成报告：是", "https://example.test"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing control-plane material %q:\n%s", want, p)
		}
	}
	for _, moved := range []string{"fact_claim_version", "review", "已撤回", "不写等级", "不做测试"} {
		if strings.Contains(p, moved) {
			t.Errorf("prompt repeats the report skill's %q; the skill body is the single source:\n%s", moved, p)
		}
	}
	body, err := skills.Body(skills.Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"fact_claim_version", "review", "已撤回", "不写等级", "不做测试"} {
		if !strings.Contains(body, want) {
			t.Errorf("report skill body lost %q", want)
		}
	}
}
