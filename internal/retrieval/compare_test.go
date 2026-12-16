package retrieval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The batch-6 contract is a read-side one: two recorded assertions are put side
// by side, and only a record whose own field names both sides is a direct
// comparison basis. These tests pin the four answers the console must not blur:
// same-fact versions, direct shared citations, indirect graph reach, and a gap
// with no relation at all.

func openCompareStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestCompareSameFactVersionsKeepJudgmentsOnTheirOwnVersion is the "同一事实
// v1→v2" acceptance sample. Failure mode it guards: a compare that reads the
// live reviews list would show the v1 pass as the current assertion's verdict,
// or a side that reads the live row would show v2 content under the v1 heading.
func TestCompareSameFactVersionsKeepJudgmentsOnTheirOwnVersion(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ev1, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof-v1.txt", Name: "proof-v1.txt"})
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof-v2.txt", Name: "proof-v2.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "标题不代表版本", Summary: "旧结论", Doc: "旧正文",
		EvidenceIDs: []string{ev1.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	// v1 judgment: a pass that names the assertion version it proved.
	v1Review, err := s.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", Notes: "旧版重跑一致"})
	if err != nil {
		t.Fatal(err)
	}
	// A claim change is a new assertion version; the old review stays on v1.
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) {
		f.Summary, f.Doc, f.EvidenceIDs = "新结论", "新正文", []string{ev2.ID}
	}); err != nil {
		t.Fatal(err)
	}
	// An attempt record on v2 must stay an attempt, never become the verdict.
	if _, err := s.ReviewFact(model.Review{
		FactID: fact.ID, Kind: model.ReviewKindAttempt, Verdict: "needs_evidence",
		Diagnostic: "复核运行没有交出可用判定",
	}); err != nil {
		t.Fatal(err)
	}

	out, err := Compare(s, CompareQuery{LeftID: fact.ID, RightID: fact.ID, LeftClaim: 1, RightClaim: 2})
	if err != nil {
		t.Fatal(err)
	}
	if out.Basis != CompareBasisSameFact {
		t.Fatalf("basis = %q, want %q", out.Basis, CompareBasisSameFact)
	}
	left, right := out.Left, out.Right
	if left.ClaimVersion != 1 || right.ClaimVersion != 2 {
		t.Fatalf("versions = %d / %d, want 1 / 2", left.ClaimVersion, right.ClaimVersion)
	}
	if left.Assertion == nil || left.Assertion.Summary != "旧结论" || left.Assertion.Doc != "旧正文" {
		t.Fatalf("左侧旧版正文未按 v1 读取: %+v", left.Assertion)
	}
	if right.Assertion == nil || right.Assertion.Summary != "新结论" || right.Assertion.Doc != "新正文" {
		t.Fatalf("右侧新版正文未按 v2 读取: %+v", right.Assertion)
	}
	// Old evidence stays with its own version, not the live evidence set.
	if len(left.Evidence) != 1 || left.Evidence[0].ID != ev1.ID {
		t.Fatalf("左侧原件 = %+v, want only %s", left.Evidence, ev1.ID)
	}
	if len(right.Evidence) != 1 || right.Evidence[0].ID != ev2.ID {
		t.Fatalf("右侧原件 = %+v, want only %s", right.Evidence, ev2.ID)
	}
	// The v1 pass is the v1 side's judgment only.
	if len(left.Reviews) != 1 || left.Reviews[0].ID != v1Review.ID || left.Reviews[0].Verdict != "pass" {
		t.Fatalf("左侧有效判断 = %+v, want the v1 pass", left.Reviews)
	}
	if len(right.Reviews) != 0 {
		t.Fatalf("旧断言的判断被套到新版本: %+v", right.Reviews)
	}
	if right.ReviewsOtherVersion != 1 {
		t.Fatalf("旧版判断计数 = %d, want 1 (counted, not applied)", right.ReviewsOtherVersion)
	}
	if len(right.ReviewAttempts) != 1 || right.ReviewAttempts[0].IsJudgment() {
		t.Fatalf("未交卷尝试 = %+v, want exactly one non-judgment", right.ReviewAttempts)
	}
	// History stays the existing paged read, with both versions listed.
	if left.History.Query != "/api/facts/"+fact.ID+"/history" {
		t.Fatalf("历史入口 = %q", left.History.Query)
	}
	if len(left.History.Versions) != 2 || left.History.Versions[0] != 1 || left.History.Versions[1] != 2 {
		t.Fatalf("历史版本 = %v, want [1 2]", left.History.Versions)
	}
	// The fact deep link carries the assertion version so a reader returns to
	// exactly this version, and the producing intent stays reachable.
	if len(left.Links) == 0 || left.Links[0].Kind != "fact" || left.Links[0].ClaimVersion != 1 {
		t.Fatalf("事实深链 = %+v, want claim_version 1", left.Links)
	}
}

// TestCompareMarksSharedCitationAsDirect is the "两条事实有同时引用双方的记录"
// sample: one intent's from/context fields plus its note plus the handoff must
// be the only direct basis; each mention carries the assertion versions the
// record bound.
func TestCompareMarksSharedCitationAsDirect(t *testing.T) {
	s := openCompareStore(t)
	producerA, err := s.CreateIntent(model.Intent{Title: "产出 A"})
	if err != nil {
		t.Fatal(err)
	}
	producerB, err := s.CreateIntent(model.Intent{Title: "产出 B"})
	if err != nil {
		t.Fatal(err)
	}
	fA, err := s.AddFact(model.Fact{IntentID: producerA.ID, Kind: "vuln", Title: "A", Summary: "a"})
	if err != nil {
		t.Fatal(err)
	}
	fB, err := s.AddFact(model.Fact{IntentID: producerB.ID, Kind: "vuln", Title: "B", Summary: "b"})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.CreateIntent(model.Intent{
		Title:          "同时引用双方",
		FromFactIDs:    []string{fA.ID},
		ContextFactIDs: []string{fB.ID},
		Notes: []model.IntentNote{{
			Kind: model.IntentNoteRetry, Text: "两项观察放在一起看", RefFactIDs: []string{fA.ID, fB.ID},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A one-sided citation must stay out of the direct basis.
	onlyA, err := s.CreateIntent(model.Intent{Title: "只引用 A", ContextFactIDs: []string{fA.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// A handoff snapshot names both facts and binds their assertion versions.
	now := time.Now()
	if _, err := s.UpdateIntent(shared.ID, func(in *model.Intent) {
		in.HandoffVersion = 1
		in.Handoff = &model.Handoff{
			ID: "h_fixture", Version: 1, Note: "接班核对", Facts: []string{fA.ID, fB.ID},
			FactClaimVersions: map[string]uint64{fA.ID: fA.ClaimVersion, fB.ID: fB.ClaimVersion},
			CreatedAt:         now,
		}
	}); err != nil {
		t.Fatal(err)
	}

	out, err := Compare(s, CompareQuery{LeftID: fA.ID, RightID: fB.ID})
	if err != nil {
		t.Fatal(err)
	}
	if out.Basis != CompareBasisDirect {
		t.Fatalf("basis = %q, want %q", out.Basis, CompareBasisDirect)
	}
	if len(out.Direct.Shared) == 0 {
		t.Fatalf("同时命名双方的记录缺失: %+v", out.Direct)
	}
	byType := map[string]CompareMention{}
	for _, m := range out.Direct.Shared {
		byType[m.RecordType] = m
	}
	intentMention, ok := byType["intent"]
	if !ok {
		t.Fatalf("意图字段未列入直接引用: %+v", out.Direct.Shared)
	}
	fields := strings.Join(intentMention.Fields, ",")
	if !strings.Contains(fields, "from_fact_ids") || !strings.Contains(fields, "context_fact_ids") {
		t.Fatalf("意图字段 = %v, want from/context", intentMention.Fields)
	}
	if intentMention.ClaimVersions[fA.ID] != fA.ClaimVersion {
		t.Fatalf("意图引用的断言版本 = %+v, want %s=v%d", intentMention.ClaimVersions, fA.ID, fA.ClaimVersion)
	}
	noteMention, ok := byType["intent_note"]
	if !ok {
		t.Fatalf("笔记引用未列入直接引用: %+v", out.Direct.Shared)
	}
	if len(noteMention.Targets) != 2 {
		t.Fatalf("笔记 targets = %v, want both sides", noteMention.Targets)
	}
	handoffMention, ok := byType["handoff"]
	if !ok {
		t.Fatalf("交接引用未列入直接引用: %+v", out.Direct.Shared)
	}
	if handoffMention.ClaimVersions[fA.ID] != fA.ClaimVersion || handoffMention.ClaimVersions[fB.ID] != fB.ClaimVersion {
		t.Fatalf("交接版本 = %+v", handoffMention.ClaimVersions)
	}
	// Shared records are the direct basis; each side's own producer intent is
	// only a one-sided citation.
	sharedIDs := map[string]bool{}
	for _, m := range out.Direct.Shared {
		sharedIDs[m.RecordType+"/"+m.RecordID] = true
	}
	if !sharedIDs["intent/"+shared.ID] || sharedIDs["intent/"+producerA.ID] || sharedIDs["intent/"+onlyA.ID] {
		t.Fatalf("直接/单侧引用划分错误: shared=%+v", sharedIDs)
	}
	if out.Direct.LeftOnlyCount != 1 {
		t.Fatalf("左侧单独引用记录 = %+v, want exactly the only-A intent", out.Direct.LeftOnly)
	}
	if out.Direct.LeftOnly[0].RecordID != onlyA.ID {
		t.Fatalf("左侧单独引用 = %+v, want %s", out.Direct.LeftOnly, onlyA.ID)
	}
}

// TestCompareWithoutSharedRecordShowsGapOnly is the "无共同引用" sample. It pumps
// every accidental-relationship generator a naive implementation might use —
// identical titles, a body that mentions the other id — and requires that none of
// them is upgraded to a relation or a "矛盾" conclusion.
func TestCompareWithoutSharedRecordShowsGapOnly(t *testing.T) {
	s := openCompareStore(t)
	inA, err := s.CreateIntent(model.Intent{Title: "甲方向"})
	if err != nil {
		t.Fatal(err)
	}
	inB, err := s.CreateIntent(model.Intent{Title: "乙方向"})
	if err != nil {
		t.Fatal(err)
	}
	fA, err := s.AddFact(model.Fact{IntentID: inA.ID, Kind: "note", Title: "同一现象", Summary: "甲的观察"})
	if err != nil {
		t.Fatal(err)
	}
	fB, err := s.AddFact(model.Fact{IntentID: inB.ID, Kind: "note", Title: "同一现象", Summary: "乙的观察", Doc: "正文里顺带提到 " + fA.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Omitting both selectors compares the current assertion with itself.
	same, err := Compare(s, CompareQuery{LeftID: fA.ID, RightID: fA.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(same.BasisNote, "同一断言版本") || strings.Contains(same.Direct.Note, "不同断言") || containsReason(same.Gaps, "两个断言版本") {
		t.Fatal(same)
	}
	out, err := Compare(s, CompareQuery{LeftID: fA.ID, RightID: fB.ID})
	if err != nil {
		t.Fatal(err)
	}
	if out.Basis != CompareBasisNone {
		t.Fatalf("basis = %q, want %q", out.Basis, CompareBasisNone)
	}
	if out.Direct.SharedCount != 0 || len(out.Direct.Shared) != 0 {
		t.Fatalf("无共同引用却报告直接依据: %+v", out.Direct)
	}
	if out.Indirect != nil && len(out.Indirect.Paths) > 0 {
		t.Fatalf("无记录关系却报告间接路径: %+v", out.Indirect.Paths)
	}
	joined := strings.Join(out.Gaps, "\n")
	if !strings.Contains(joined, "未找到同时引用双方的记录") {
		t.Fatalf("缺口未点名缺双方引用: %v", out.Gaps)
	}
	// Same title and the body mention are retained as material/clue only.
	if len(out.Hints) != 1 || out.Hints[0].Kind != "body_id_mention" || out.Hints[0].Verified {
		t.Fatalf("正文提及应只作未核实线索: %+v", out.Hints)
	}
	// The read must not turn absence of a relation into a verdict about the facts.
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "矛盾") {
		t.Fatalf("无共同引用的对照不得下「矛盾」结论: %s", raw)
	}
}

// TestCompareWithoutSharedRecordShowsIndirectGraphPathOnly guards the middle
// case: no record names both, but a recorded mount/produce chain connects them.
// It must be labelled indirect with its path, not promoted to a direct basis and
// not treated as a disagreement.
func TestCompareWithoutSharedRecordShowsIndirectGraphPathOnly(t *testing.T) {
	s := openCompareStore(t)
	seed, err := s.CreateIntent(model.Intent{Title: "种子"})
	if err != nil {
		t.Fatal(err)
	}
	fA, err := s.AddFact(model.Fact{IntentID: seed.ID, Kind: "note", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	mid, err := s.CreateIntent(model.Intent{Title: "中间", FromFactIDs: []string{fA.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fC, err := s.AddFact(model.Fact{IntentID: mid.ID, Kind: "note", Title: "C"})
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.CreateIntent(model.Intent{Title: "末尾", FromFactIDs: []string{fC.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fB, err := s.AddFact(model.Fact{IntentID: last.ID, Kind: "note", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}

	out, err := Compare(s, CompareQuery{LeftID: fA.ID, RightID: fB.ID})
	if err != nil {
		t.Fatal(err)
	}
	if out.Basis != CompareBasisIndirect {
		t.Fatalf("basis = %q, want %q; shared=%+v", out.Basis, CompareBasisIndirect, out.Direct.Shared)
	}
	if out.Direct.SharedCount != 0 {
		t.Fatalf("同一链路上的挂载不是同时引用双方: %+v", out.Direct.Shared)
	}
	if out.Indirect == nil || len(out.Indirect.Paths) != 1 {
		t.Fatalf("间接路径缺失: %+v", out.Indirect)
	}
	path := out.Indirect.Paths[0]
	want := []string{"fact:" + fA.ID, "intent:" + mid.ID, "fact:" + fC.ID, "intent:" + last.ID, "fact:" + fB.ID}
	if strings.Join(path.Nodes, " > ") != strings.Join(want, " > ") {
		t.Fatalf("路径 = %v, want %v", path.Nodes, want)
	}
	if len(path.Edges) != 4 || path.Hops != 4 {
		t.Fatalf("路径边 = %+v / hops=%d", path.Edges, path.Hops)
	}
}

// TestCompareWithdrawnSideKeepsOriginalAndReason is the "一侧撤回" sample: the
// row, its text and its originals stay readable, the withdrawal reason is shown,
// and the side is marked as unusable as a current basis — without deleting it.
func TestCompareWithdrawnSideKeepsOriginalAndReason(t *testing.T) {
	s := openCompareStore(t)
	inA, err := s.CreateIntent(model.Intent{Title: "已撤回方向"})
	if err != nil {
		t.Fatal(err)
	}
	inB, err := s.CreateIntent(model.Intent{Title: "另一方向"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s.AddEvidence(model.Evidence{IntentID: inA.ID, URI: "in_a/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fA, err := s.AddFact(model.Fact{IntentID: inA.ID, Kind: "vuln", Title: "旧结论", Summary: "原文保留", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fB, err := s.AddFact(model.Fact{IntentID: inB.ID, Kind: "vuln", Title: "另一结论", Summary: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(fA.ID, "operator", "", "原作者确认记录有误"); err != nil {
		t.Fatal(err)
	}

	out, err := Compare(s, CompareQuery{LeftID: fA.ID, RightID: fB.ID})
	if err != nil {
		t.Fatal(err)
	}
	side := out.Left
	if !side.Withdrawn || side.Retraction == nil {
		t.Fatalf("撤回未标出: %+v", side)
	}
	if side.Retraction.Reason != "原作者确认记录有误" {
		t.Fatalf("撤回理由 = %q", side.Retraction.Reason)
	}
	if side.Assertion == nil || side.Assertion.Summary != "原文保留" {
		t.Fatalf("撤回后原文丢失: %+v", side.Assertion)
	}
	if len(side.Evidence) != 1 || side.Evidence[0].ID != ev.ID {
		t.Fatalf("撤回后原件丢失: %+v", side.Evidence)
	}
	joined := strings.Join(out.Gaps, "\n")
	if !strings.Contains(joined, "已撤回") || !strings.Contains(joined, "不能作为当前依据") {
		t.Fatalf("撤回未按不可用说明: %v", out.Gaps)
	}
}

// TestCompareEvidenceStatusAndUnattributedOriginals covers the batch-4 material
// boundaries: multiple originals cannot be attributed to one condition, a
// referenced original with no ledger row is a gap, a missing file / digest
// mismatch / missing digest are named, and a version that the journal does not
// have stays unknown instead of borrowing the current row.
func TestCompareEvidenceStatusAndUnattributedOriginals(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	caseRoot := filepath.Join(dir, "cases")
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_a"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(caseRoot, "in_a", name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return "in_a/" + name
	}
	sum := func(content string) string {
		h := sha256.Sum256([]byte(content))
		return hex.EncodeToString(h[:])
	}
	okURI := write("ok.txt", "proof-bytes")
	mismatchURI := write("tampered.txt", "changed-after-admission")
	noDigestURI := write("nodigest.txt", "x")
	evOK, err := s.AddEvidence(model.Evidence{IntentID: "in_a", URI: okURI, Name: "ok.txt", Digest: sum("proof-bytes")})
	if err != nil {
		t.Fatal(err)
	}
	evMismatch, err := s.AddEvidence(model.Evidence{IntentID: "in_a", URI: mismatchURI, Name: "tampered.txt", Digest: sum("original-bytes")})
	if err != nil {
		t.Fatal(err)
	}
	evNoDigest, err := s.AddEvidence(model.Evidence{IntentID: "in_a", URI: noDigestURI, Name: "nodigest.txt"})
	if err != nil {
		t.Fatal(err)
	}
	// The row records a digest but the file was never written: the original is
	// missing while the ledger row still exists.
	evMissingFile, err := s.AddEvidence(model.Evidence{IntentID: "in_a", URI: "in_a/gone.txt", Name: "gone.txt", Digest: sum("gone-bytes")})
	if err != nil {
		t.Fatal(err)
	}
	missingID := "ev_missing_fixture"
	fact, err := s.AddFact(model.Fact{
		IntentID: "in_a", Kind: "vuln", Title: "多原件", Summary: "s",
		EvidenceIDs: []string{evOK.ID, missingID, evNoDigest.ID, evMismatch.ID, evMissingFile.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddFact(model.Fact{IntentID: "in_b", Kind: "note", Title: "other"})
	if err != nil {
		t.Fatal(err)
	}

	out, err := Compare(s, CompareQuery{LeftID: fact.ID, RightID: other.ID, CaseRoot: caseRoot})
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]CompareEvidence{}
	for _, ev := range out.Left.Evidence {
		status[ev.ID] = ev
	}
	if ev := status[evOK.ID]; ev.DigestStatus != "verified" || !ev.Found {
		t.Fatalf("完好原件状态 = %+v, want verified", ev)
	}
	if ev := status[evMismatch.ID]; ev.DigestStatus != "mismatch" {
		t.Fatalf("摘要不符状态 = %+v, want mismatch", ev)
	}
	if ev := status[evNoDigest.ID]; ev.DigestStatus != "no_digest" {
		t.Fatalf("无摘要状态 = %+v, want no_digest", ev)
	}
	if ev := status[missingID]; ev.Found || ev.DigestStatus != "no_row" {
		t.Fatalf("缺原件行状态 = %+v, want found=false/no_row", ev)
	}
	if ev := status[evMissingFile.ID]; !ev.Found || ev.DigestStatus != "missing" {
		t.Fatalf("原件文件缺失状态 = %+v, want found/missing", ev)
	}
	if len(out.Left.MissingEvidenceIDs) != 1 || out.Left.MissingEvidenceIDs[0] != missingID {
		t.Fatalf("缺原件清单 = %v", out.Left.MissingEvidenceIDs)
	}
	attributed := 0
	for _, ev := range out.Left.Evidence {
		if ev.Attribution == "unattributed" {
			attributed++
		}
	}
	if attributed != len(out.Left.Evidence) {
		t.Fatalf("多原件应全部标未归属: %+v", out.Left.Evidence)
	}
	joined := strings.Join(out.Gaps, "\n")
	for _, want := range []string{"未归属", "内容与登记摘要不符", "没有登记摘要", "没有对应原件行", "文件已不存在"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺口缺 %q: %v", want, out.Gaps)
		}
	}
	// A version the journal never recorded is unknown, not the current row.
	unknown, err := Compare(s, CompareQuery{LeftID: fact.ID, RightID: other.ID, LeftClaim: 99})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Left.ClaimVersionKnown || unknown.Left.Assertion != nil {
		t.Fatalf("不存在的断言版本被当成有效内容: %+v", unknown.Left)
	}
	if !containsReason(unknown.Left.Unknown, "没有断言 v99") {
		t.Fatalf("未知版本未说明: %v", unknown.Left.Unknown)
	}
}

// All readers need totals, including the one that never clips the lists.
func TestCompareImpactCounts(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "i", FromFactIDs: []string{"a"}}}, Goals: []model.Goal{{ID: "g", From: []string{"a"}}}}
	v := compareGraphReach(db, "a", "b").LeftImpact
	if v.IntentsTotal != 1 || v.GoalsTotal != 1 {
		t.Fatal(v)
	}
}

// A title edit after journal initialization cannot date the original assertion.
func TestCompareBaselineThenRename(t *testing.T) {
	f := model.Fact{ID: "a", ClaimVersion: 1}
	rows := []compareJournalRow{{Decoded: true, Fact: f, Operation: "baseline"}, {Decoded: true, Fact: f, Operation: "update", At: time.Now()}}
	got := compareTimes(nil, f, 1, &rows[1], rows, &f)
	if got.EnteredAt != nil || !containsReason(got.Unknown, "基线") {
		t.Fatal(got)
	}
}

// Legacy receipts name a fact without identifying an assertion.
func TestCompareLegacyReviewVersion(t *testing.T) {
	db := store.DB{Reviews: []model.Review{{ID: "r", FactID: "a", Verdict: "pass"}}}
	d := scanCompareDirect(db, "a", "a", 1)
	if len(d.Shared) != 1 || len(d.Shared[0].ClaimVersions) != 0 {
		t.Fatal(d)
	}
}

// Neither a clipped list nor a bounded path search covers the entire ledger.
func TestCompareLimitsAreVisible(t *testing.T) {
	r := CompareResult{Left: CompareSide{FactID: "a"}, Right: CompareSide{FactID: "b"}, Indirect: &CompareIndirect{}, Direct: CompareDirect{Truncated: true, SharedCount: 101, Shared: []CompareMention{{}}}}
	gaps := compareGaps(r)
	if !containsReason(gaps, "已展示部分") || !containsReason(gaps, "8 跳内") {
		t.Fatal(gaps)
	}
}
