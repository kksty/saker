package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/material"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/verifier"
)

type acceptanceConflictBody struct {
	Code    string             `json:"code"`
	Error   string             `json:"error"`
	GoalID  string             `json:"goal_id"`
	Changes []acceptanceChange `json:"changes"`
}

type materialRejectionBody struct {
	Code      string                `json:"code"`
	Error     string                `json:"error"`
	FactID    string                `json:"fact_id"`
	Material  material.Assessment   `json:"material"`
	Materials []material.Assessment `json:"materials"`
}

func acceptanceFixture(t *testing.T) (*Server, *model.Goal, model.Fact, model.Evidence) {
	t.Helper()
	s, p := newBindingServer(t)
	ev := addEvidenceFile(t, p.Store, s.CaseRoot, "in_1/limit.go", "limit.go", "text/plain",
		[]byte("package sample\nconst Limit = 3\n"))
	f, err := p.Store.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "源码常量 Limit 为 3", EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := p.Store.AddGoal(model.Goal{Statement: "确认源码中的 Limit 常量"})
	if err != nil {
		t.Fatal(err)
	}
	return s, &g, f, ev
}

func getAcceptanceDraft(t *testing.T, s *Server, goalID string, from []string) (acceptanceDraft, []byte) {
	t.Helper()
	path := "/api/goals/" + goalID + "/acceptance"
	if len(from) > 0 {
		q := url.Values{}
		for _, id := range from {
			q.Add("from", id)
		}
		path += "?" + q.Encode()
	}
	rec := call(t, s, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	raw := append([]byte(nil), rec.Body.Bytes()...)
	var draft acceptanceDraft
	if err := json.Unmarshal(raw, &draft); err != nil {
		t.Fatalf("decode acceptance draft: %v (%s)", err, string(raw))
	}
	return draft, raw
}

func findReceiptItem(items []model.ReceiptItem, factID string) *model.ReceiptItem {
	for i := range items {
		if items[i].Fact == factID {
			return &items[i]
		}
	}
	return nil
}

func findAcceptanceChange(changes []acceptanceChange, kind, id string) *acceptanceChange {
	for i := range changes {
		if changes[i].Kind == kind && changes[i].ID == id {
			return &changes[i]
		}
	}
	return nil
}

func findManifestExclusion(r *model.CoverageReceipt, key string) *model.ReceiptItem {
	if r.Manifest == nil {
		return nil
	}
	for i := range r.Manifest.Exclusions {
		if r.Manifest.Exclusions[i].Key == key {
			return &r.Manifest.Exclusions[i]
		}
	}
	return nil
}

func TestSameSourceOriginalSupportsSourceAndArtifactAcceptanceWithoutReview(t *testing.T) {
	s, p := newBindingServer(t)
	st := p.Store
	ev := addEvidenceFile(t, st, s.CaseRoot, "in_1/limit.go", "limit.go", "text/plain",
		[]byte("package sample\nconst Limit = 3\n"))
	src, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "source", Title: "源码 Limit 为 3", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	art, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "artifact", Title: "工件 Limit 为 3", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range []model.Fact{src, art} {
		g, err := st.AddGoal(model.Goal{Statement: "确认同一份源码里的 Limit 常量：" + f.Kind})
		if err != nil {
			t.Fatal(err)
		}
		rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
			"from": []string{f.ID}, "note": "同一源码原件的 " + f.Kind + " 观察支持该验收",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s completion sharing the same source original = %d %s", f.Kind, rec.Code, rec.Body.String())
		}
		var stamped model.Goal
		if err := json.Unmarshal(rec.Body.Bytes(), &stamped); err != nil {
			t.Fatal(err)
		}
		if !stamped.Met || stamped.Coverage == nil {
			t.Fatalf("%s completion lost its receipt: %+v", f.Kind, stamped)
		}
		item := findReceiptItem(stamped.Coverage.Full, f.ID)
		if item == nil || item.FactClaimVersion != f.ClaimVersion || item.ReasonCode != material.CodeRegistered {
			t.Fatalf("%s full receipt item = %+v, want claim version and material code", f.Kind, item)
		}
	}

	probe := &reviewProbeExec{}
	s.Verifier = verifier.New(st, probe, s.CaseRoot)
	for _, f := range []model.Fact{src, art} {
		if store.ReviewEligible(f) {
			t.Fatalf("%s became review-eligible", f.Kind)
		}
		rec := call(t, s, http.MethodPost, "/api/facts/"+f.ID+"/verify", nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s manual verify = %d %s, want 409 not-eligible", f.Kind, rec.Code, rec.Body.String())
		}
	}
	rec := call(t, s, http.MethodPost, "/api/facts/verify-pending", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued":0`) {
		t.Fatalf("verify-pending with only source/artifact = %d %s, want queued 0", rec.Code, rec.Body.String())
	}
	if probe.count() != 0 {
		t.Fatalf("source/artifact material entered the independent review queue: %d runs", probe.count())
	}

	for _, f := range []model.Fact{src, art} {
		rec := call(t, s, http.MethodGet, "/api/facts/"+f.ID+"/uses", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s uses = %d %s", f.Kind, rec.Code, rec.Body.String())
		}
		var a material.Assessment
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		if !a.Acceptance.Allowed || a.Review.Allowed || a.Review.State != material.StateNotReviewEligible ||
			a.Review.Code != material.CodeReviewNotEligible || a.Report.Code != material.CodeScopeMaterial || a.FindingEligible() {
			t.Fatalf("%s uses assessment = %+v, want acceptance yes / review no / scope material", f.Kind, a)
		}
	}
}

func TestClueWithOriginalAndAlteredOriginalGiveDistinctAcceptanceReasons(t *testing.T) {
	s, p := newBindingServer(t)
	st := p.Store
	ev := addEvidenceFile(t, st, s.CaseRoot, "in_1/proof.txt", "proof.txt", "text/plain", []byte("original proof"))
	clue, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "有原件的线索", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	clueGoal, err := st.AddGoal(model.Goal{Statement: "线索能否支持验收"})
	if err != nil {
		t.Fatal(err)
	}
	clueDraft, _ := getAcceptanceDraft(t, s, clueGoal.ID, []string{clue.ID})
	if len(clueDraft.Materials) != 1 || clueDraft.Materials[0].Acceptance.Code != material.CodeClueOnly {
		t.Fatalf("clue draft materials = %+v, want clue_only acceptance", clueDraft.Materials)
	}
	cluePartial := findReceiptItem(clueDraft.CoverageReceipt.Partial, clue.ID)
	if cluePartial == nil || cluePartial.ReasonCode != material.CodeClueOnly || !strings.Contains(cluePartial.Reason, "线索") {
		t.Fatalf("clue receipt item = %+v, want clue_only with legacy clue wording", cluePartial)
	}
	if cluePartial.FactClaimVersion != clue.ClaimVersion {
		t.Fatalf("clue receipt item claim version = %d, want %d", cluePartial.FactClaimVersion, clue.ClaimVersion)
	}
	if findReceiptItem(clueDraft.CoverageReceipt.Full, clue.ID) != nil {
		t.Fatalf("clue with a registered original was listed as full evidence: %+v", clueDraft.CoverageReceipt.Full)
	}

	rec := call(t, s, http.MethodPost, "/api/goals/"+clueGoal.ID+"/complete", map[string]any{
		"from": []string{clue.ID}, "note": "线索有原件，应该可以用",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("clue completion = %d %s, want 400 material rejection", rec.Code, rec.Body.String())
	}
	var clueReject materialRejectionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &clueReject); err != nil {
		t.Fatal(err)
	}
	if clueReject.Code != material.CodeClueOnly || clueReject.Material.Acceptance.State != material.StateClueOnly ||
		!strings.Contains(clueReject.Error, "线索") || !strings.Contains(clueReject.Error, "用途受限") {
		t.Fatalf("clue rejection = %s, want code clue_only and the use-restricted wording", rec.Body.String())
	}
	if strings.Contains(clueReject.Error, "原件校验失败") {
		t.Fatalf("clue rejection reused the integrity-failure wording: %s", clueReject.Error)
	}
	if goalByIDFromStore(t, s, clueGoal.ID).Met {
		t.Fatal("clue rejection still stamped the goal")
	}

	if err := os.WriteFile(filepath.Join(s.CaseRoot, "in_1", "proof.txt"), []byte("rewritten proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	vuln, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "原件被改过的结论", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	usesRec := call(t, s, http.MethodGet, "/api/facts/"+vuln.ID+"/uses", nil)
	if usesRec.Code != http.StatusOK {
		t.Fatalf("altered uses = %d %s", usesRec.Code, usesRec.Body.String())
	}
	var altered material.Assessment
	if err := json.Unmarshal(usesRec.Body.Bytes(), &altered); err != nil {
		t.Fatal(err)
	}
	if altered.Acceptance.Allowed || altered.Acceptance.State != material.StateEvidenceAltered ||
		altered.Acceptance.Code != material.CodeEvidenceIntegrity || !strings.Contains(altered.Acceptance.Reason, "原件校验失败") {
		t.Fatalf("altered original uses = %+v, want evidence_integrity", altered.Acceptance)
	}
	if altered.Acceptance.Code == clueReject.Code || altered.Acceptance.Reason == clueReject.Material.Acceptance.Reason {
		t.Fatalf("clue and altered original collapsed to the same reason: %q / %q", clueReject.Material.Acceptance.Reason, altered.Acceptance.Reason)
	}

	altGoal, err := st.AddGoal(model.Goal{Statement: "原件被改后能否验收"})
	if err != nil {
		t.Fatal(err)
	}
	altDraft, _ := getAcceptanceDraft(t, s, altGoal.ID, []string{vuln.ID})
	if len(altDraft.Materials) != 1 || altDraft.Materials[0].Acceptance.Code != material.CodeEvidenceIntegrity {
		t.Fatalf("altered draft materials = %+v, want evidence_integrity", altDraft.Materials)
	}
	altReceipt := findReceiptItem(altDraft.CoverageReceipt.Full, vuln.ID)
	if altReceipt == nil || altReceipt.ReasonCode != material.CodeRegistered ||
		!strings.Contains(altReceipt.Reason, "本次未重算字节") {
		t.Fatalf("altered coverage receipt item = %+v, want registered-but-not-rehashed wording", altReceipt)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+altGoal.ID+"/complete", map[string]any{
		"from": []string{vuln.ID}, "note": "原件应该已经校验",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("altered completion = %d %s, want 400 material rejection", rec.Code, rec.Body.String())
	}
	var altReject materialRejectionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &altReject); err != nil {
		t.Fatal(err)
	}
	if altReject.Code != material.CodeEvidenceIntegrity || altReject.Material.Acceptance.State != material.StateEvidenceAltered ||
		!strings.Contains(altReject.Error, "原件校验失败") {
		t.Fatalf("altered rejection = %s, want code evidence_integrity and 原件校验失败", rec.Body.String())
	}
	if altReject.Code == clueReject.Code {
		t.Fatalf("clue and altered original used the same rejection code %q", altReject.Code)
	}
	if goalByIDFromStore(t, s, altGoal.ID).Met {
		t.Fatal("altered original still stamped the goal")
	}
}

func TestAcceptanceDraftReadThenCompleteWithExpectedReferences(t *testing.T) {
	s, g, f, ev := acceptanceFixture(t)
	draft, raw := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	if draft.GoalID != g.ID || draft.GoalRevision != s.Store.GoalRevision(g.ID) {
		t.Fatalf("draft goal references = %+v, want current goal revision", draft)
	}
	if len(draft.From) != 1 || draft.From[0] != f.ID || draft.FromClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatalf("draft fact references = %+v / %+v", draft.From, draft.FromClaimVersions)
	}
	if draft.EvidenceDigests[ev.ID] != ev.Digest {
		t.Fatalf("draft evidence digests = %+v, want %s", draft.EvidenceDigests, ev.Digest)
	}
	if draft.CoverageReceipt == nil {
		t.Fatal("draft has no coverage receipt")
	}
	item := findReceiptItem(draft.CoverageReceipt.Full, f.ID)
	if item == nil || item.FactClaimVersion != f.ClaimVersion || item.ReasonCode != material.CodeRegistered {
		t.Fatalf("draft receipt item = %+v, want registered material with claim version", item)
	}
	if len(draft.Materials) != 1 || !draft.Materials[0].Acceptance.Allowed || !draft.Materials[0].FindingEligible() {
		t.Fatalf("draft materials = %+v, want an acceptable finding", draft.Materials)
	}

	rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": draft.From, "note": "按验收读取时的原件与断言版本确认达成",
		"expected": json.RawMessage(raw),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete with verbatim draft response = %d %s", rec.Code, rec.Body.String())
	}
	var stamped model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &stamped); err != nil {
		t.Fatal(err)
	}
	if !stamped.Met || stamped.Coverage == nil || stamped.FromClaimVersions[f.ID] != f.ClaimVersion || stamped.ReceiptStale {
		t.Fatalf("stamped goal = %+v", stamped)
	}

	second, err := s.Store.AddGoal(model.Goal{Statement: "用 expected 子对象再次验收"})
	if err != nil {
		t.Fatal(err)
	}
	draft2, _ := getAcceptanceDraft(t, s, second.ID, []string{f.ID})
	rec = call(t, s, http.MethodPost, "/api/goals/"+second.ID+"/complete", map[string]any{
		"from": draft2.From, "note": "按读取端 expected 子对象确认达成", "expected": draft2.Expected,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete with draft.expected = %d %s", rec.Code, rec.Body.String())
	}
	if got := goalByIDFromStore(t, s, second.ID); !got.Met || got.Coverage == nil {
		t.Fatalf("second goal not stamped with a receipt: %+v", got)
	}
}

func TestAcceptanceCorrectionAfterReadReturns409AndKeepsOldReceipt(t *testing.T) {
	s, oldGoal, f, ev := acceptanceFixture(t)
	rec := call(t, s, http.MethodPost, "/api/goals/"+oldGoal.ID+"/complete", map[string]any{
		"from": []string{f.ID}, "note": "更正前的断言已经足以验收",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("initial completion = %d %s", rec.Code, rec.Body.String())
	}
	oldStamp := goalByIDFromStore(t, s, oldGoal.ID)
	if !oldStamp.Met || oldStamp.Coverage == nil || len(oldStamp.Coverage.Full) != 1 {
		t.Fatalf("initial receipt = %+v", oldStamp.Coverage)
	}
	oldItem := oldStamp.Coverage.Full[0]

	freshGoal, err := s.Store.AddGoal(model.Goal{Statement: "更正后重新验收同一断言"})
	if err != nil {
		t.Fatal(err)
	}
	draft, _ := getAcceptanceDraft(t, s, freshGoal.ID, []string{f.ID})

	corrected, err := s.Store.UpdateFact(f.ID, func(x *model.Fact) { x.Summary = "更正：源码常量实际为 4" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion != f.ClaimVersion+1 || len(corrected.EvidenceIDs) != 1 || corrected.EvidenceIDs[0] != ev.ID {
		t.Fatalf("corrected fact = %+v, want claim version %d with the same original", corrected, f.ClaimVersion+1)
	}

	rec = call(t, s, http.MethodPost, "/api/goals/"+freshGoal.ID+"/complete", map[string]any{
		"from": draft.From, "note": "用旧读取结果验收更正后的断言", "expected": draft.Expected,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete after assertion correction = %d %s, want 409 acceptance_changed", rec.Code, rec.Body.String())
	}
	var conflict acceptanceConflictBody
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != "acceptance_changed" {
		t.Fatalf("correction conflict code = %q, want acceptance_changed", conflict.Code)
	}
	if conflict.GoalID != freshGoal.ID {
		t.Fatalf("correction conflict goal id = %q", conflict.GoalID)
	}
	change := findAcceptanceChange(conflict.Changes, "claim_version", f.ID)
	if change == nil {
		t.Fatalf("correction conflict changes = %+v, want a claim_version entry", conflict.Changes)
	}
	if change.From != strconv.FormatUint(f.ClaimVersion, 10) || change.To != strconv.FormatUint(corrected.ClaimVersion, 10) {
		t.Fatalf("claim version change = %+v, want %d -> %d", change, f.ClaimVersion, corrected.ClaimVersion)
	}
	if change.Description == "" || !strings.Contains(change.Description, "断言版本变化") {
		t.Fatalf("claim version change description = %q", change.Description)
	}
	if len(conflict.Changes) != 1 {
		t.Fatalf("correction conflict listed unrelated changes: %+v", conflict.Changes)
	}
	if goalByIDFromStore(t, s, freshGoal.ID).Met {
		t.Fatal("409 acceptance_changed still stamped the goal")
	}

	oldNow := goalByIDFromStore(t, s, oldGoal.ID)
	if !oldNow.Met || oldNow.Coverage == nil || len(oldNow.Coverage.Full) != 1 {
		t.Fatalf("old receipt vanished after correction: %+v", oldNow.Coverage)
	}
	oldNowItem := oldNow.Coverage.Full[0]
	if oldNowItem.FactClaimVersion != oldItem.FactClaimVersion || oldNowItem.Reason != oldItem.Reason ||
		oldNowItem.ReasonCode != oldItem.ReasonCode || oldNowItem.Fact != oldItem.Fact {
		t.Fatalf("old receipt was rewritten: before=%+v after=%+v", oldItem, oldNowItem)
	}
	if !oldNow.ReceiptStale || !containsString(oldNow.ReceiptChanged, f.ID) {
		t.Fatalf("old receipt stale flags = stale:%v changed:%v, want the store's stale mechanism", oldNow.ReceiptStale, oldNow.ReceiptChanged)
	}
	histRec := call(t, s, http.MethodGet, "/api/goals/"+oldGoal.ID+"/revisions", nil)
	if histRec.Code != http.StatusOK {
		t.Fatalf("old goal revisions = %d %s", histRec.Code, histRec.Body.String())
	}
	var history struct {
		Revisions []goalRevisionRow `json:"revisions"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, row := range history.Revisions {
		if row.CoverageReceipt == nil {
			continue
		}
		it := findReceiptItem(row.CoverageReceipt.Full, f.ID)
		if it != nil && it.FactClaimVersion == f.ClaimVersion && it.ReasonCode == material.CodeRegistered {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("goal revision history dropped the receipt bound to claim v%d: %+v", f.ClaimVersion, history.Revisions)
	}

	redraft, _ := getAcceptanceDraft(t, s, freshGoal.ID, []string{f.ID})
	if redraft.FromClaimVersions[f.ID] != corrected.ClaimVersion {
		t.Fatalf("re-read claim version = %d, want %d", redraft.FromClaimVersions[f.ID], corrected.ClaimVersion)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+freshGoal.ID+"/complete", map[string]any{
		"from": redraft.From, "note": "按更正后的断言版本重新验收", "expected": redraft.Expected,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete after re-read = %d %s", rec.Code, rec.Body.String())
	}
	freshNow := goalByIDFromStore(t, s, freshGoal.ID)
	if !freshNow.Met || freshNow.Coverage == nil {
		t.Fatalf("fresh goal after re-read = %+v", freshNow)
	}
	freshItem := findReceiptItem(freshNow.Coverage.Full, f.ID)
	if freshItem == nil || freshItem.FactClaimVersion != corrected.ClaimVersion {
		t.Fatalf("fresh receipt item = %+v, want claim version %d", freshItem, corrected.ClaimVersion)
	}
}

func TestAcceptanceRejectsGoalRevisionChangeWithoutStamping(t *testing.T) {
	s, g, f, _ := acceptanceFixture(t)
	draft, _ := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	before := s.Store.GoalRevision(g.ID)
	rec := call(t, s, http.MethodPut, "/api/goals/"+g.ID+"/coverage", map[string]any{
		"revision":       before,
		"coverage_scope": map[string]any{"hosts": []string{"host:10.0.0.5"}, "path_prefixes": []string{"/"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("goal coverage edit = %d %s", rec.Code, rec.Body.String())
	}
	after := s.Store.GoalRevision(g.ID)
	if after == draft.GoalRevision {
		t.Fatalf("goal revision stayed %d after a scope edit", after)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": draft.From, "note": "用旧读取结果验收已改修订的目标", "expected": draft.Expected,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete after goal revision = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var conflict acceptanceConflictBody
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != "acceptance_changed" {
		t.Fatalf("goal revision conflict code = %q", conflict.Code)
	}
	change := findAcceptanceChange(conflict.Changes, "goal_revision", "")
	if change == nil || change.From != strconv.FormatUint(draft.GoalRevision, 10) || change.To != strconv.FormatUint(after, 10) {
		t.Fatalf("goal revision change = %+v, want %d -> %d", change, draft.GoalRevision, after)
	}
	if !strings.Contains(change.Description, "目标修订变化") {
		t.Fatalf("goal revision change description = %q", change.Description)
	}
	if goalByIDFromStore(t, s, g.ID).Met {
		t.Fatal("goal revision conflict still stamped the goal")
	}
	redraft, _ := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	if redraft.GoalRevision != after {
		t.Fatalf("re-read goal revision = %d, want %d", redraft.GoalRevision, after)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": redraft.From, "note": "按新的目标修订重新读取后验收", "expected": redraft.Expected,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete after re-reading goal revision = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAcceptanceRejectsTaskDocumentRevisionChangeWithoutStamping(t *testing.T) {
	s, g, f, _ := acceptanceFixture(t)
	rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": g.Statement, "revision": 0,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed task document = %d %s", rec.Code, rec.Body.String())
	}
	draft, _ := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	if draft.DocumentRevision == 0 {
		t.Fatalf("draft did not name the task document revision: %+v", draft)
	}
	rec = call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "确认源码中的 Limit 常量（验收口径已更新）", "revision": draft.DocumentRevision,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit task document = %d %s", rec.Code, rec.Body.String())
	}
	doc, ok := s.Store.Document(store.DocumentTask)
	if !ok || doc.Revision == draft.DocumentRevision {
		t.Fatalf("task document revision did not move: %+v", doc)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": draft.From, "note": "用旧文档修订验收", "expected": draft.Expected,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete after document revision = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var conflict acceptanceConflictBody
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != "acceptance_changed" {
		t.Fatalf("document revision conflict code = %q", conflict.Code)
	}
	docChange := findAcceptanceChange(conflict.Changes, "document_revision", "")
	if docChange == nil || docChange.From != strconv.FormatUint(draft.DocumentRevision, 10) ||
		docChange.To != strconv.FormatUint(doc.Revision, 10) {
		t.Fatalf("document revision change = %+v, want %d -> %d", docChange, draft.DocumentRevision, doc.Revision)
	}
	if !strings.Contains(docChange.Description, "任务文档修订变化") {
		t.Fatalf("document revision change description = %q", docChange.Description)
	}
	if goalByIDFromStore(t, s, g.ID).Met {
		t.Fatal("document revision conflict still stamped the goal")
	}
}

func TestAcceptanceRejectsEvidenceChangeAfterReadWithoutStamping(t *testing.T) {
	s, g, f, ev := acceptanceFixture(t)
	draft, _ := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	rewritten := []byte("package sample\nconst Limit = 4\n")
	if err := os.WriteFile(filepath.Join(s.CaseRoot, "in_1", "limit.go"), rewritten, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(rewritten)
	actual := hex.EncodeToString(sum[:])
	rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": draft.From, "note": "用旧原件摘要验收", "expected": draft.Expected,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete after original rewrite = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var conflict acceptanceConflictBody
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != "acceptance_changed" {
		t.Fatalf("original rewrite conflict code = %q", conflict.Code)
	}
	change := findAcceptanceChange(conflict.Changes, "evidence_digest", ev.ID)
	if change == nil {
		t.Fatalf("original rewrite changes = %+v, want evidence_digest for %s", conflict.Changes, ev.ID)
	}
	if change.From != ev.Digest || change.To != actual {
		t.Fatalf("evidence digest change = %+v, want %s -> %s", change, ev.Digest, actual)
	}
	if !strings.Contains(change.Description, "原件校验失败") {
		t.Fatalf("evidence digest change description = %q, want the integrity failure explained", change.Description)
	}
	if findAcceptanceChange(conflict.Changes, "claim_version", f.ID) != nil {
		t.Fatalf("original rewrite was mislabelled as a claim version change: %+v", conflict.Changes)
	}
	if goalByIDFromStore(t, s, g.ID).Met {
		t.Fatal("409 acceptance_changed still stamped the goal after original rewrite")
	}

	redraft, _ := getAcceptanceDraft(t, s, g.ID, []string{f.ID})
	if len(redraft.Materials) != 1 || redraft.Materials[0].Acceptance.Code != material.CodeEvidenceIntegrity {
		t.Fatalf("re-read materials = %+v, want evidence_integrity", redraft.Materials)
	}
	item := findReceiptItem(redraft.CoverageReceipt.Full, f.ID)
	if item == nil || item.ReasonCode != material.CodeRegistered || !strings.Contains(item.Reason, "本次未重算字节") {
		t.Fatalf("re-read receipt item = %+v, want registered-but-not-rehashed wording", item)
	}
	rec = call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": draft.From, "note": "旧客户端没有 expected 也要拒绝被改原件",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("legacy complete after original rewrite = %d %s, want 400 evidence_integrity", rec.Code, rec.Body.String())
	}
	var rejected materialRejectionBody
	if err := json.Unmarshal(rec.Body.Bytes(), &rejected); err != nil {
		t.Fatal(err)
	}
	if rejected.Code != material.CodeEvidenceIntegrity || !strings.Contains(rejected.Error, "原件校验失败") {
		t.Fatalf("legacy complete after original rewrite = %s", rec.Body.String())
	}
	if goalByIDFromStore(t, s, g.ID).Met {
		t.Fatal("legacy complete still stamped the goal after original rewrite")
	}

	removedServer, removedGoal, removedFact, removedEv := acceptanceFixture(t)
	removedDraft, _ := getAcceptanceDraft(t, removedServer, removedGoal.ID, []string{removedFact.ID})
	if err := os.Remove(filepath.Join(removedServer.CaseRoot, "in_1", "limit.go")); err != nil {
		t.Fatal(err)
	}
	rec = call(t, removedServer, http.MethodPost, "/api/goals/"+removedGoal.ID+"/complete", map[string]any{
		"from": removedDraft.From, "note": "原件被删除后仍用旧摘要验收", "expected": removedDraft.Expected,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete after original removal = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var removedConflict acceptanceConflictBody
	if err := json.Unmarshal(rec.Body.Bytes(), &removedConflict); err != nil {
		t.Fatal(err)
	}
	removedChange := findAcceptanceChange(removedConflict.Changes, "evidence_digest", removedEv.ID)
	if removedChange == nil || removedChange.From != removedEv.Digest || removedChange.To != "" {
		t.Fatalf("removed original change = %+v, want %s -> empty digest", removedChange, removedEv.Digest)
	}
	if !strings.Contains(removedChange.Description, "原件不在") {
		t.Fatalf("removed original change description = %q, want 原件不在", removedChange.Description)
	}
	if goalByIDFromStore(t, removedServer, removedGoal.ID).Met {
		t.Fatal("409 acceptance_changed still stamped the goal after original removal")
	}
}

func TestCompleteGoalWithoutExpectedStaysCompatible(t *testing.T) {
	s, g, f, _ := acceptanceFixture(t)
	rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/complete", map[string]any{
		"from": []string{f.ID}, "note": "旧客户端不带 expected 也应能完成",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy complete without expected = %d %s", rec.Code, rec.Body.String())
	}
	var stamped model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &stamped); err != nil {
		t.Fatal(err)
	}
	if !stamped.Met || stamped.Coverage == nil || stamped.FromClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatalf("legacy stamped goal = %+v", stamped)
	}
	item := findReceiptItem(stamped.Coverage.Full, f.ID)
	if item == nil || item.FactClaimVersion != f.ClaimVersion || item.ReasonCode != material.CodeRegistered {
		t.Fatalf("legacy receipt item = %+v", item)
	}
}

func TestFactUsesEndpointExportsFiveMaterialDecisions(t *testing.T) {
	s, _, f, ev := acceptanceFixture(t)
	rec := call(t, s, http.MethodGet, "/api/facts/"+f.ID+"/uses", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uses = %d %s", rec.Code, rec.Body.String())
	}
	var a material.Assessment
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if a.FactID != f.ID || a.ClaimVersion != f.ClaimVersion || a.Kind != f.Kind {
		t.Fatalf("uses identity = %+v", a)
	}
	if !a.Registration.Allowed || !a.Acceptance.Allowed || !a.Coverage.Allowed {
		t.Fatalf("uses registration/acceptance/coverage = %+v / %+v / %+v, want usable", a.Registration, a.Acceptance, a.Coverage)
	}
	if !a.Review.Allowed || a.Review.Code != material.CodeReviewEligible || a.Report.Code != material.CodeFinding {
		t.Fatalf("uses review/report = %+v / %+v, want review-eligible finding", a.Review, a.Report)
	}
	if len(a.Evidence) != 1 || a.Evidence[0].ID != ev.ID || a.Evidence[0].State != material.StateUsable {
		t.Fatalf("uses evidence = %+v, want the verified original", a.Evidence)
	}

	clue, err := s.Store.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "带原件的线索", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	rec = call(t, s, http.MethodGet, "/api/facts/"+clue.ID+"/uses", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("clue uses = %d %s", rec.Code, rec.Body.String())
	}
	var clueUses material.Assessment
	if err := json.Unmarshal(rec.Body.Bytes(), &clueUses); err != nil {
		t.Fatal(err)
	}
	if clueUses.Acceptance.Code != material.CodeClueOnly || clueUses.Coverage.Code != material.CodeClueOnly ||
		clueUses.Report.Code != material.CodeClueMaterial || clueUses.Review.Code != material.CodeReviewNotEligible ||
		clueUses.FindingEligible() || clueUses.BasisEligible() {
		t.Fatalf("clue uses = %+v, want clue-only in every use", clueUses)
	}
	if rec := call(t, s, http.MethodGet, "/api/facts/nope/uses", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown fact uses = %d %s, want 404", rec.Code, rec.Body.String())
	}
}

func TestCoverageReceiptReasonCodesFollowMaterialDecisions(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, DataDir: dir}
	goal, err := st.AddGoal(model.Goal{Statement: "材料用途回执"})
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{URI: "in_1/ok.txt", Digest: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	add := func(f model.Fact) model.Fact {
		t.Helper()
		f.IntentID = "in_1"
		out, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	full := add(model.Fact{Kind: "vuln", Title: "完整材料", EvidenceIDs: []string{e.ID}})
	clue := add(model.Fact{Kind: "note", Title: "有原件的线索", EvidenceIDs: []string{e.ID}})
	pending := add(model.Fact{Kind: "vuln", Title: "声明原件未确认", PendingEvidence: []string{"raw/pending.txt"}})
	refsOnly := add(model.Fact{Kind: "vuln", Title: "只有引用", Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/x.txt"}}})
	mixed := add(model.Fact{
		Kind: "vuln", Title: "有原件也有未登记引用", EvidenceIDs: []string{e.ID},
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target.example/x"}},
	})
	missingRow := add(model.Fact{Kind: "vuln", Title: "引用了无账本行的原件", EvidenceIDs: []string{"e_missing"}})

	r := s.coverageReceipt(goal.ID, []string{full.ID, clue.ID, pending.ID, refsOnly.ID, mixed.ID, missingRow.ID})
	fullItem := findReceiptItem(r.Full, full.ID)
	if fullItem == nil || fullItem.ReasonCode != material.CodeRegistered || fullItem.FactClaimVersion != full.ClaimVersion ||
		fullItem.Reason != fullMaterialReason {
		t.Fatalf("full receipt item = %+v, want registered reason_code, claim version and legacy wording", fullItem)
	}
	if len(r.Full) != 1 {
		t.Fatalf("full bucket = %+v, want only the fully registered material", r.Full)
	}
	wantCodes := map[string]string{
		clue.ID:       material.CodeClueOnly,
		pending.ID:    material.CodeEvidencePending,
		refsOnly.ID:   material.CodeReferencesOnly,
		mixed.ID:      material.CodeReferencesAlso,
		missingRow.ID: material.CodeEvidenceMissing,
	}
	wantWords := map[string]string{
		clue.ID:       "线索",
		pending.ID:    "未确认登记",
		refsOnly.ID:   "只有引用",
		mixed.ID:      refsAlsoPartialReason,
		missingRow.ID: "证据行不在账本里",
	}
	for id, code := range wantCodes {
		item := findReceiptItem(r.Partial, id)
		if item == nil {
			t.Fatalf("partial receipt missing %s: %+v", id, r.Partial)
		}
		if item.ReasonCode != code {
			t.Fatalf("partial %s reason_code = %q, want %q (reason %q)", id, item.ReasonCode, code, item.Reason)
		}
		if !strings.Contains(item.Reason, wantWords[id]) {
			t.Fatalf("partial %s reason = %q, want %q", id, item.Reason, wantWords[id])
		}
	}
	if mixedItem := findReceiptItem(r.Partial, mixed.ID); mixedItem != nil && mixedItem.Reason != refsAlsoPartialReason {
		t.Fatalf("evidence+refs reason = %q, want legacy %q", mixedItem.Reason, refsAlsoPartialReason)
	}
	for _, f := range []model.Fact{clue, pending, refsOnly, mixed, missingRow} {
		item := findReceiptItem(r.Partial, f.ID)
		if item != nil && item.FactClaimVersion != f.ClaimVersion {
			t.Fatalf("partial %s claim version = %d, want %d", f.ID, item.FactClaimVersion, f.ClaimVersion)
		}
	}
}

func TestCoverageReceiptManifestAndCoverageReasonCodes(t *testing.T) {
	s, st, goal, factA, e := manifestReceiptFixture(t, 3)
	r := s.coverageReceipt(goal.ID, []string{factA.ID})
	observed := manifestMember(r, "10.0.0.5|endpoint|/a")
	if observed == nil || observed.ReasonCode != material.CodeRegistered || observed.FactClaimVersion != factA.ClaimVersion {
		t.Fatalf("manifest observed row = %+v, want registered reason_code and claim version", observed)
	}
	missing := manifestMember(r, "10.0.0.5|endpoint|/b")
	if missing == nil || missing.Status != model.ReceiptMissing || missing.ReasonCode != material.CodeNoEvidence {
		t.Fatalf("manifest missing row = %+v, want no_evidence reason_code", missing)
	}

	if _, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "/b 只有笔记未测",
		EntityRef: "host:10.0.0.5", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/b"},
		EvidenceIDs: []string{e.ID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetGoalCoverageScope(goal.ID, &model.GoalCoverage{Hosts: []string{"host:10.0.0.5"}, PathPrefixes: []string{"/"}}); err != nil {
		t.Fatal(err)
	}
	scoped := s.coverageReceipt(goal.ID, []string{factA.ID})
	if len(scoped.BlindSpots) == 0 {
		t.Fatalf("scoped receipt has no blind spots: %+v", scoped)
	}
	for _, bs := range scoped.BlindSpots {
		if bs.ReasonCode != receiptCodeUntested {
			t.Fatalf("blind spot = %+v, want reason_code %q", bs, receiptCodeUntested)
		}
	}

	if _, _, err := st.SaveGoalCoverage(st.GoalRevision(goal.ID), goal.ID, nil, false, &model.CoverageManifest{
		Mode:   model.CoverageModeAll,
		Source: "goal-document@v1",
		Members: []model.CoverageMember{
			{Key: "10.0.0.5|endpoint|/a"}, {Key: "10.0.0.5|endpoint|/b"}, {Key: "10.0.0.5|endpoint|/c"},
		},
		Excluded: []model.CoverageExclusion{{Key: "10.0.0.5|endpoint|/c", Reason: "操作员豁免"}},
	}, true, "", "", "operator"); err != nil {
		t.Fatal(err)
	}
	excluded := s.coverageReceipt(goal.ID, []string{factA.ID})
	excl := findManifestExclusion(excluded, "10.0.0.5|endpoint|/c")
	if excl == nil || excl.Status != model.ReceiptExcluded || excl.ReasonCode != receiptCodeExcluded {
		t.Fatalf("manifest exclusion = %+v, want reason_code %q", excl, receiptCodeExcluded)
	}

	e2, err := st.AddEvidence(model.Evidence{
		URI: "in_1/a2.html", Name: "a2.html",
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(factA.ID, func(f *model.Fact) { f.EvidenceIDs = []string{e.ID, e2.ID} }); err != nil {
		t.Fatal(err)
	}
	unattributed := s.coverageReceipt(goal.ID, []string{factA.ID})
	un := manifestMember(unattributed, "10.0.0.5|endpoint|/a")
	if un == nil || un.Status != model.ReceiptUnattributed || un.ReasonCode != receiptCodeUnattributed {
		t.Fatalf("manifest unattributed row = %+v, want reason_code %q", un, receiptCodeUnattributed)
	}
}
