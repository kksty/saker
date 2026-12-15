package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The handoff index points at the replaced run's frozen input versions (from the
// run row) and compares each premise's frozen assertion with the current
// assertion. It copies versions only: the old fact body is never pasted into the
// prompt, and a missing row or unrecorded map stays unknown.
func TestHandoffSectionRendersSourceRunPremiseVersions(t *testing.T) {
	db := store.DB{Facts: []model.Fact{
		{ID: "f_changed", Kind: "vuln", Title: "当前标题", Summary: "CURRENT-BODY", Doc: "CURRENT-DOC", ClaimVersion: 3},
		{ID: "f_context", Kind: "host", Title: "上下文", Summary: "ctx", ClaimVersion: 4},
	}}
	h := model.Handoff{FromRun: "r_old", Version: 1}
	auth := handoffAuthorization{
		Briefing:  "范围",
		SourceRun: "r_old", SourceRunFound: true,
		SourcePremiseClaimVersions: map[string]uint64{"f_changed": 2, "f_missing": 1},
		SourcePremiseVersions:      map[string]uint64{"f_changed": 4, "f_missing": 2},
		SourceContextFactVersions:  map[string]uint64{"f_context": 7},
	}
	got := handoffSection(db, model.Intent{ID: "in_1"}, h, auth)
	for _, want := range []string{
		"### 被替换 run 的冻结前提版本（引用，不复制正文）",
		"GET $SAKER_BATTLE/runs/r_old",
		"`f_changed`：断言 v2 / 记录 v4；当前断言 v3，已不同；旧版按 claim_version=2 读取",
		"`f_missing`：断言 v1 / 记录 v2；当前快照不存在（无法比较）",
		"`f_context`：记录 v7；当前断言 v4（仅作对照，当时断言版本未记录）",
		"旧内容按显式版本读取",
		"claim_version=<n>",
		"record_version=<m>",
		"历史版本只供核对当时依据，不构成本轮当前前提",
		"旧版核验记录仍仅操作员可读",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff source versions missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "OLD-SOURCE-BODY") || strings.Contains(got, "OLD-SOURCE-DOC") {
		t.Fatalf("handoff copied old body text:\n%s", got)
	}
}

// A missing run, a run with no frozen maps and a handoff with no replaced run
// are three different statements; none is filled from the current ledger.
func TestHandoffSectionNamesUnknownSourceRunVersions(t *testing.T) {
	db := store.DB{Facts: []model.Fact{{ID: "f_1", Kind: "note", Title: "当前", ClaimVersion: 5}}}
	missing := handoffSection(db, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_missing"},
		handoffAuthorization{SourceRun: "r_missing"})
	if !strings.Contains(missing, "未在当前账本中找到") || strings.Contains(missing, "claim_version=5") {
		t.Fatalf("missing source run = %s", missing)
	}
	empty := handoffSection(db, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_empty"},
		handoffAuthorization{SourceRun: "r_empty", SourceRunFound: true})
	if !strings.Contains(empty, "未记录冻结前提/上下文版本") {
		t.Fatalf("empty source maps = %s", empty)
	}
	none := handoffSection(db, model.Intent{ID: "in_1"}, model.Handoff{}, handoffAuthorization{})
	if !strings.Contains(none, "没有记录被替换的 run；没有可读取的冻结前提版本") {
		t.Fatalf("no source run = %s", none)
	}
}

// A continuation turn sees the same snapshot as history: its source run is
// located from the snapshot and its frozen premise versions are rendered the
// same way, without turning them into this round's current premises.
func TestHandoffHistorySectionRendersSourceRunVersions(t *testing.T) {
	db := store.DB{
		Runs: []model.Run{{
			ID: "r_old", IntentID: "in_1",
			PremiseClaimVersions: map[string]uint64{"f_1": 2},
			PremiseVersions:      map[string]uint64{"f_1": 4},
		}},
		Facts: []model.Fact{{ID: "f_1", Kind: "vuln", Title: "当前", ClaimVersion: 3}},
	}
	got := handoffHistorySection(db, model.Intent{ID: "in_1", Attempts: 2}, model.Handoff{
		Version: 1, FromRun: "r_old", FromGeneration: 1, ToGeneration: 2,
	})
	for _, want := range []string{
		"被替换 run 的冻结前提版本（引用，不复制正文）",
		"`f_1`：断言 v2 / 记录 v4；当前断言 v3，已不同；旧版按 claim_version=2 读取",
		"旧版核验记录仍仅操作员可读",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("continuation handoff history missing %q:\n%s", want, got)
		}
	}
}

// A handoff written before both version maps existed must not print a made-up
// "v0": a missing record version is reported as unrecorded, and the old read
// hint uses only the version that is actually known.
func TestHandoffFactsDoesNotInventZeroVersion(t *testing.T) {
	db := store.DB{Facts: []model.Fact{
		{ID: "f_changed", Kind: "vuln", Title: "当前", ClaimVersion: 2},
		{ID: "f_withdrawn", Kind: "vuln", Title: "撤回", ClaimVersion: 1, RetractedAt: timePtr()},
	}}
	got := handoffSection(db, model.Intent{ID: "in_1"}, model.Handoff{
		Version: 1, Facts: []string{"f_changed", "f_withdrawn"},
		FactClaimVersions: map[string]uint64{"f_changed": 1, "f_withdrawn": 1},
	}, handoffAuthorization{})
	if strings.Contains(got, "v0") || strings.Contains(got, "记录 v0") {
		t.Fatalf("handoff invented a zero version:\n%s", got)
	}
	for _, want := range []string{
		"`f_changed`：交接时断言 v1，当前断言 v2；引用已过期，旧版可按 claim_version=1 读取核对",
		"`f_withdrawn`：已撤回；不再作为本轮依据；旧版本可按显式版本读取核对",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff facts missing %q:\n%s", want, got)
		}
	}
	// A zero value in an old/malformed map is unknown, not "v0".
	zero := handoffSection(db, model.Intent{ID: "in_1"}, model.Handoff{
		Version: 1, Facts: []string{"f_changed"},
		FactClaimVersions: map[string]uint64{"f_changed": 0},
		FactVersions:      map[string]uint64{"f_changed": 0},
	}, handoffAuthorization{})
	if strings.Contains(zero, "v0") {
		t.Fatalf("handoff invented a zero version from a zero map value:\n%s", zero)
	}
	if !strings.Contains(zero, "`f_changed`：交接时未记录断言版本；当前断言 v2") {
		t.Fatalf("zero map value was not treated as unrecorded:\n%s", zero)
	}
}

func timePtr() *time.Time {
	t := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	return &t
}

// The archived brief is a redacted copy, not the live prompt. The handoff says
// so and reports the file/digest check instead of promising the bytes exist.
func TestHandoffSectionSourceArchiveIntegrity(t *testing.T) {
	base := handoffAuthorization{
		Briefing: "范围", SourceRun: "r_old", SourceBrief: "in_1/.saker/briefs/r_old.md",
		SourceArchiveStatus: model.BriefArchiveArchived,
	}
	cases := []struct {
		name      string
		integrity string
		note      string
		want      []string
		banned    []string
	}{
		{"verified", BriefArchiveIntegrityVerified, "", []string{"文件存在，字节数与摘要一致", "脱敏副本，不是实时提示的逐字原文"}, []string{"按路径可回看当时逐字原文"}},
		{"missing", BriefArchiveIntegrityMissing, "归档文件不存在或不可读", []string{"归档文件缺失或不可读", "不能按路径回看"}, []string{"文件存在，字节数与摘要一致"}},
		{"mismatch", BriefArchiveIntegrityMismatch, "归档文件内容与账本记录摘要不符", []string{"与记录摘要不符", "不能当作该 run 的下发原文"}, []string{"文件存在，字节数与摘要一致"}},
		{"unchecked", BriefArchiveIntegrityUnchecked, "记录没有归档摘要", []string{"未校验或无法校验", "不保证可按路径读取"}, []string{"文件存在，字节数与摘要一致"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auth := base
			auth.SourceArchiveIntegrity = tc.integrity
			auth.SourceArchiveIntegrityNote = tc.note
			got := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_old"}, auth)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("handoff missing %q:\n%s", want, got)
				}
			}
			for _, bad := range tc.banned {
				if strings.Contains(got, bad) {
					t.Fatalf("handoff still claims %q:\n%s", bad, got)
				}
			}
		})
	}
	// An archived status with no path is still a missing archive, not a
	// readable one.
	noPath := handoffSection(store.DB{}, model.Intent{ID: "in_1"}, model.Handoff{FromRun: "r_old"},
		handoffAuthorization{SourceRun: "r_old", SourceArchiveStatus: model.BriefArchiveArchived})
	if !strings.Contains(noPath, "标记为已归档，但没有可读取的归档路径") || !strings.Contains(noPath, "不能按路径回看") {
		t.Fatalf("archived without path = %s", noPath)
	}
}

// verifyBriefArchive resolves the stored (cases-root relative) path, checks the
// recorded byte count and SHA-256, and reports missing/mismatch/unchecked. It
// never rewrites the file or the ledger.
func TestVerifyBriefArchiveChecksFileAndDigest(t *testing.T) {
	s, _ := newBindingServer(t)
	caseDir := filepath.Join(s.CaseRoot, "in_1", ".saker", "briefs")
	if err := os.MkdirAll(caseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(caseDir, "r_old.md")
	body := []byte("redacted dispatch text")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	run := model.Run{ID: "r_old", BriefPath: "in_1/.saker/briefs/r_old.md", BriefArchive: &model.BriefArchive{
		Status: model.BriefArchiveArchived, Path: "in_1/.saker/briefs/r_old.md",
		SHA256: hex.EncodeToString(sum[:]), Bytes: len(body),
	}}
	if got, note := s.verifyBriefArchive(run); got != BriefArchiveIntegrityVerified || note != "" {
		t.Fatalf("verify intact = %q %q", got, note)
	}
	if err := os.WriteFile(path, []byte("tampered dispatch text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, note := s.verifyBriefArchive(run); got != BriefArchiveIntegrityMismatch || note == "" {
		t.Fatalf("verify tampered = %q %q", got, note)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.verifyBriefArchive(run); got != BriefArchiveIntegrityMissing {
		t.Fatalf("verify removed = %q", got)
	}
	run.BriefArchive.SHA256 = ""
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.verifyBriefArchive(run); got != BriefArchiveIntegrityUnchecked {
		t.Fatalf("verify without digest = %q", got)
	}
}

// The source-run pointer is readable as one run, with the same visibility rules
// as the run journal: an executor sees its own direction, and a support run is
// absent from a session.
func TestGetRunReturnsFrozenInputVersions(t *testing.T) {
	f := newAgentFixture(t)
	run, err := f.p.Store.AddRun(model.Run{
		IntentID: f.src.ID, Node: "local", Status: model.RunDone,
		PremiseClaimVersions: map[string]uint64{"f_1": 2},
		PremiseVersions:      map[string]uint64{"f_1": 4},
		ContextFactVersions:  map[string]uint64{"f_ctx": 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/runs/"+run.ID, nil)
	req = req.WithContext(WithIdentity(req.Context(), f.srcID))
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := serveMux(t, f.srv, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("own run = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Run struct {
			PremiseClaimVersions map[string]uint64 `json:"premise_claim_versions"`
			PremiseVersions      map[string]uint64 `json:"premise_versions"`
			ContextFactVersions  map[string]uint64 `json:"context_fact_versions"`
		} `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Run.PremiseClaimVersions["f_1"] != 2 || out.Run.PremiseVersions["f_1"] != 4 || out.Run.ContextFactVersions["f_ctx"] != 7 {
		t.Fatalf("frozen run maps = %+v", out.Run)
	}
	// The participant face ($SAKER_AGENT) serves the same single-run read.
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/runs/"+run.ID, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"premise_claim_versions"`) {
		t.Fatalf("participant own run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.call(t, f.tgtID, http.MethodGet, "/api/runs/"+run.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("participant peer run = %d %s", rec.Code, rec.Body.String())
	}
	// A peer's run is not readable through the per-run read.
	req = httptest.NewRequest(http.MethodGet, "/api/runs/"+run.ID, nil)
	req = req.WithContext(WithIdentity(req.Context(), f.tgtID))
	req = req.WithContext(WithAgentSurface(req.Context()))
	if rec := serveMux(t, f.srv, req); rec.Code != http.StatusForbidden {
		t.Fatalf("peer run = %d %s", rec.Code, rec.Body.String())
	}
	// Support runs stay absent from a session.
	support, err := f.p.Store.AddRun(model.Run{IntentID: f.src.ID, Node: "local", Purpose: "verifier"})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/runs/"+support.ID, nil)
	req = req.WithContext(WithIdentity(req.Context(), f.srcID))
	req = req.WithContext(WithAgentSurface(req.Context()))
	if rec := serveMux(t, f.srv, req); rec.Code != http.StatusNotFound {
		t.Fatalf("support run for session = %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/runs/"+support.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("support run for participant face = %d %s", rec.Code, rec.Body.String())
	}
	// The operator still sees it.
	if rec := call(t, f.srv, http.MethodGet, "/api/runs/"+support.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("support run for operator = %d %s", rec.Code, rec.Body.String())
	}
}

// The dispatch path fills handoffAuthorization from the source run and checks
// the archived file against BriefArchive. The delivered prompt therefore names
// the frozen premise versions and the file/digest result, not the old body and
// not an unverified "verbatim" promise.
func TestHandoffDispatchCarriesSourcePremiseVersionsAndArchiveIntegrity(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &briefExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })

	fact, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "当前断言", Summary: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{"s2", "s3"} {
		if _, err := p.Store.UpdateFact(fact.ID, func(cur *model.Fact) { cur.Summary = summary }); err != nil {
			t.Fatal(err)
		}
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "交接意图", Description: "d", FromFactIDs: []string{fact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	src, err := p.Store.AddRun(model.Run{
		IntentID: in.ID, Node: "local", Status: model.RunDone,
		PremiseClaimVersions: map[string]uint64{fact.ID: 2},
		PremiseVersions:      map[string]uint64{fact.ID: 4},
		ContextFactVersions:  map[string]uint64{"f_ctx": 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	rel := in.ID + "/.saker/briefs/" + src.ID + ".md"
	abs := filepath.Join(s.CaseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatal(err)
	}
	body := []byte("redacted brief bytes for " + src.ID)
	if err := os.WriteFile(abs, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if _, err := p.Store.UpdateRun(src.ID, func(r *model.Run) {
		r.BriefPath = rel
		r.BriefArchive = &model.BriefArchive{
			Status: model.BriefArchiveArchived, Path: rel,
			SHA256: hex.EncodeToString(sum[:]), Bytes: len(body),
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID, i.Attempts = model.StatusPending, src.ID, 1
		i.Handoff = &model.Handoff{FromRun: src.ID, Note: "接手"}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatalf("start handoff run: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	prompt := ex.promptAt(0)
	for _, want := range []string{
		"### 被替换 run 的冻结前提版本（引用，不复制正文）",
		"GET $SAKER_BATTLE/runs/" + src.ID,
		"`" + fact.ID + "`：断言 v2 / 记录 v4；当前断言 v3，已不同；旧版按 claim_version=2 读取",
		"`f_ctx`：记录 v7；当前快照不存在",
		"文件存在，字节数与摘要一致",
		"脱敏副本，不是实时提示的逐字原文",
		"不构成本轮当前前提",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("handoff prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "按路径可回看当时逐字原文") {
		t.Fatalf("handoff prompt still claims verbatim live text:\n%s", prompt)
	}

	// Tampering with the archived bytes is reported on the next replacement
	// prompt: the source run still names a path, but the digest no longer
	// matches and the prompt must not promise the file is usable.
	if err := os.WriteFile(abs, []byte("tampered brief bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	in2, err := p.Store.CreateIntent(model.Intent{Title: "被篡改归档的交接", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	src2, err := p.Store.AddRun(model.Run{
		IntentID: in2.ID, Node: "local", Status: model.RunDone,
		BriefPath: rel, BriefArchive: &model.BriefArchive{
			Status: model.BriefArchiveArchived, Path: rel,
			SHA256: hex.EncodeToString(sum[:]), Bytes: len(body),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in2.ID, func(i *model.Intent) {
		i.Status, i.RunID, i.Attempts = model.StatusPending, src2.ID, 1
		i.Handoff = &model.Handoff{FromRun: src2.ID, Note: "接手"}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in2.ID); err != nil {
		t.Fatalf("start tampered handoff run: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() >= 2 })
	tampered := ""
	for i := 0; i < ex.count(); i++ {
		if got := ex.promptAt(i); strings.Contains(got, "归档文件与记录摘要不符") {
			tampered = got
			break
		}
	}
	if tampered == "" {
		t.Fatalf("tampered archive was not reported in any handoff prompt (prompts=%d)", ex.count())
	}
	for _, want := range []string{"归档文件与记录摘要不符", "不能当作该 run 的下发原文"} {
		if !strings.Contains(tampered, want) {
			t.Fatalf("tampered archive prompt missing %q:\n%s", want, tampered)
		}
	}
	if strings.Contains(tampered, "文件存在，字节数与摘要一致") {
		t.Fatalf("tampered archive prompt still claims verified:\n%s", tampered)
	}
}
