package ledger

// 生效时间的边界测试：文档声明的生效时间、观察时间和平台入账时间各用各的字段。
// 缺失生效时间保留「未提供」，不用观察或入账时间代填；更正生效时间产生新断言
// 版本，重读同一行省略该字段不删除已记录的生效时间。

import (
	"testing"
	"time"
)

func TestDeclarationKeepsEffectiveTimeSeparateFromObservationAndEntry(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	seen := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	effective := time.Date(2026, 12, 3, 17, 30, 0, 0, time.UTC)
	line := applyLine("eff-1", "负责人：乙", 0)
	line.ObservedAt = &seen
	line.EffectiveAt = &effective
	res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if f.EffectiveAt == nil || !f.EffectiveAt.Equal(effective) {
		t.Fatalf("effective_at = %v, want %v", f.EffectiveAt, effective)
	}
	if f.ObservedAt == nil || !f.ObservedAt.Equal(seen) {
		t.Fatalf("observed_at = %v, want %v", f.ObservedAt, seen)
	}
	if f.CreatedAt.IsZero() || f.CreatedAt.Equal(effective) || f.CreatedAt.Equal(seen) {
		t.Fatalf("created_at 被生效或观察时间污染: %v", f.CreatedAt)
	}

	// Re-reading the same declaration without effective_at must not erase the
	// recorded effective time (same optional-value rule as observed_at).
	second := applyLine("eff-1", "负责人：乙", 0)
	second.ObservedAt = &seen
	if _, err := ApplyDeclaration(st, "in_1", run.ID, second, nil); err != nil {
		t.Fatal(err)
	}
	kept, _ := st.FactByID(res.FactID)
	if kept.EffectiveAt == nil || !kept.EffectiveAt.Equal(effective) || kept.ClaimVersion != f.ClaimVersion {
		t.Fatalf("省略 effective_at 清掉或改动了已记录值: %+v", kept)
	}

	// A corrected effective time is a new assertion version and fingerprint.
	later := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	corrected := applyLine("eff-1", "负责人：乙", 0)
	corrected.ObservedAt = &seen
	corrected.EffectiveAt = &later
	if _, err := ApplyDeclaration(st, "in_1", run.ID, corrected, nil); err != nil {
		t.Fatal(err)
	}
	updated, _ := st.FactByID(res.FactID)
	if updated.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("更正生效时间 = v%d, want v%d", updated.ClaimVersion, f.ClaimVersion+1)
	}
	if updated.ClaimHash == f.ClaimHash {
		t.Fatal("生效时间改变没有产生新指纹")
	}
	if updated.EffectiveAt == nil || !updated.EffectiveAt.Equal(later) {
		t.Fatalf("更正后的 effective_at = %v, want %v", updated.EffectiveAt, later)
	}
}

func TestDeclarationWithoutEffectiveTimeLeavesItUnprovided(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	res, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("eff-none", "没有声明生效时间", 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := st.FactByID(res.FactID)
	if f.EffectiveAt != nil {
		t.Fatalf("省略 effective_at 被代填: %v", f.EffectiveAt)
	}
	if f.ObservedAt != nil {
		t.Fatalf("省略 effective_at 影响了 observed_at: %v", f.ObservedAt)
	}
}
