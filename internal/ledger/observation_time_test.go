package ledger

// 观察时间与账本时刻的边界测试：观察时间由声明者在有原件依据时填写，缺失时保留
// 未知。平台记录的提示生成、文件保存、工具结束与入账时刻都不能代填 observed_at。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// 省略 observed_at 仍可声明：事实入账，观察时间保持未知，不被入账时刻代填。
// 同一声明被再次读取（live 监视与收口重放）也不改变这一点。
func TestDeclarationWithoutObservedAtKeepsObservationUnknown(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-nodate", "没有原件时间依据", 0)
	if line.ObservedAt != nil {
		t.Fatalf("fixture should omit observed_at")
	}
	res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if f.ObservedAt != nil {
		t.Fatalf("省略 observed_at 被代填为观察时间: %v", f.ObservedAt)
	}
	if f.CreatedAt.IsZero() {
		t.Fatal("入账时刻丢失")
	}
	before := f.ClaimVersion
	// 收口重读同一行：不改断言版本，也不凭空出现观察时间。
	again, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed {
		t.Fatalf("identical re-read changed the row: %+v", again)
	}
	got, _ := st.FactByID(res.FactID)
	if got.ObservedAt != nil || got.ClaimVersion != before {
		t.Fatalf("重读后 = observed_at:%v v%d, want unknown/v%d", got.ObservedAt, got.ClaimVersion, before)
	}
}

// 更正观察时间沿用断言修订：新版本、新指纹；旧指纹与旧回执保留。
func TestCorrectedObservedAtStartsANewClaimVersion(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	first := applyLine("obs-1", "第一次", 0)
	t1 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	first.ObservedAt = &t1
	res, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	original, _ := st.FactByID(res.FactID)
	pass, err := st.ReviewFact(model.Review{
		FactID: original.ID, Verdict: "pass",
		ClaimVersion: original.ClaimVersion, ClaimHash: original.ClaimHash,
	})
	if err != nil {
		t.Fatal(err)
	}

	t2 := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	second := applyLine("obs-1", "第一次", 0)
	second.ObservedAt = &t2
	if _, err := ApplyDeclaration(st, "in_1", run.ID, second, nil); err != nil {
		t.Fatal(err)
	}
	corrected, _ := st.FactByID(res.FactID)
	if corrected.ClaimVersion != original.ClaimVersion+1 {
		t.Fatalf("更正观察时间 = v%d, want v%d", corrected.ClaimVersion, original.ClaimVersion+1)
	}
	if corrected.ObservedAt == nil || !corrected.ObservedAt.Equal(t2) {
		t.Fatalf("更正后的观察时间 = %v, want %v", corrected.ObservedAt, t2)
	}
	if corrected.ClaimHash == original.ClaimHash {
		t.Fatal("观察时间改变没有产生新指纹")
	}
	reviews := st.Reviews(corrected.ID)
	if len(reviews) != 1 || reviews[0].ID != pass.ID || reviews[0].ClaimVersion != original.ClaimVersion {
		t.Fatalf("旧回执没有按旧版本保留: %+v", reviews)
	}
	entries, _ := st.FactClaimEntries(corrected.ID)
	if len(entries) != 2 || entries[0].Hash != original.ClaimHash || !entries[0].EnteredKnown ||
		entries[1].Hash != corrected.ClaimHash || !entries[1].EnteredKnown {
		t.Fatalf("版本时间线 = %+v", entries)
	}
}

// 更正时省略 observed_at 不等于删除已记录的观察时间：同一声明身份的重读/更正
// 不应把旧时间清空成未知，也不应因此改变断言版本（除非其它内容变了）。
func TestRedeclarationOmissionKeepsRecordedObservedAt(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	first := applyLine("obs-keep", "第一次", 0)
	observed := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	first.ObservedAt = &observed
	res, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 同一声明身份的新行省略 observed_at，只改摘要。
	second := applyLine("obs-keep", "第二次", 0)
	if _, err := ApplyDeclaration(st, "in_1", run.ID, second, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := st.FactByID(res.FactID)
	if got.ObservedAt == nil || !got.ObservedAt.Equal(observed) {
		t.Fatalf("省略 observed_at 清掉了已记录的观察时间: %v", got.ObservedAt)
	}
	if got.ClaimVersion != 2 {
		t.Fatalf("摘要更正 = v%d, want v2", got.ClaimVersion)
	}
}

// 文件通道同样不代填：证据文件的保存时间、收口时刻都不是观察时间。即使证据采集
// 使用了文件 mtime 判断「新文件」，事实的 observed_at 也保持未知。
func TestFileChannelDoesNotUseFileTimesAsObservedAt(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Ingestor{Store: st, MaxEvidence: 5}
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"没有观察时间","summary":"只有文件保存时间","evidence":["raw.txt"]}`+"\n")
	proofPath := filepath.Join(workDir, "raw.txt")
	writeFile(t, proofPath, "proof bytes")
	fileTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(proofPath, fileTime, fileTime); err != nil {
		t.Fatal(err)
	}
	if n := g.OnFinish(run.ID, "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}
	facts := st.ListFacts("in_x", 0)
	var declared *model.Fact
	for i := range facts {
		if facts[i].Origin == model.OriginDeclared {
			declared = &facts[i]
			break
		}
	}
	if declared == nil {
		t.Fatalf("declared fact missing: %+v", facts)
	}
	if declared.ObservedAt != nil {
		t.Fatalf("文件保存时间/入账时刻被代填为观察时间: %v", declared.ObservedAt)
	}
	if len(declared.EvidenceIDs) != 1 {
		t.Fatalf("evidence not preserved: %+v", declared)
	}
}
