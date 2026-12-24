package retrieval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestHistorySeparatesCreationDeclarationEntryAndReadTimes(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	fact, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "昨日建档", Summary: "s",
		CreatedAt: created,
		Invocation: &model.DeclarationInvocation{
			RunID: "r_today", SessionID: "sess-1", TurnID: "turn-1", CallID: "call-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	declaredAt := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	writeRunJournal(t, dir, "r_today", map[string]any{
		"kind": "tool_call", "session_id": "sess-1", "turn_id": "turn-1",
		"call_id": "call-1", "at": declaredAt,
	})
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "昨日建档（改名）" }); err != nil {
		t.Fatal(err)
	}
	observed := time.Now().Add(-3 * time.Minute).Truncate(time.Second)
	beforeCorrect := time.Now()
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.ObservedAt = &observed }); err != nil {
		t.Fatal(err)
	}

	page, err := History(s, "fact", fact.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.History) != 3 {
		t.Fatalf("history rows = %d, want create/title/correct: %+v", len(page.History), page.History)
	}
	if page.ReadAt.Before(beforeCorrect) {
		t.Fatalf("read_at = %v, want the read time", page.ReadAt)
	}
	for _, e := range page.History {
		if e.FirstCreatedAt == nil || !e.FirstCreatedAt.Equal(created) {
			t.Fatalf("首次创建时刻 = %v, want %v", e.FirstCreatedAt, created)
		}
		if e.EnteredAt == nil {
			t.Fatalf("入账时刻缺失: %+v", e)
		}
		if e.EnteredAt.Equal(created) {
			t.Fatalf("入账时刻被建档时间冒充: %+v", e)
		}
	}
	current := page.History[len(page.History)-1]
	if current.DeclaredAt == nil || !current.DeclaredAt.Equal(declaredAt) {
		t.Fatalf("声明调用时刻 = %v, want %v", current.DeclaredAt, declaredAt)
	}
	if !current.EnteredAt.After(beforeCorrect.Add(-time.Second)) {
		t.Fatalf("更正版本的入账时刻 = %v, want today", current.EnteredAt)
	}
	titleOnly := page.History[1]
	if !titleOnly.EnteredAt.Equal(*page.History[0].EnteredAt) {
		t.Fatalf("标题编辑刷新了断言入账时刻: v1=%v title=%v", page.History[0].EnteredAt, titleOnly.EnteredAt)
	}
}

func TestHistoryMarksMissingDeclarationCallUnknown(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	fact, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "文件声明", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := History(s, "fact", fact.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.History) != 1 {
		t.Fatalf("history rows = %d", len(page.History))
	}
	e := page.History[0]
	if e.DeclaredAt != nil {
		t.Fatalf("缺少调用引用却有声明调用时刻: %v", e.DeclaredAt)
	}
	if e.FirstCreatedAt == nil || e.EnteredAt == nil {
		t.Fatalf("首次创建/入账时刻缺失: %+v", e)
	}
	if !containsReason(e.Unknown, "缺少声明调用引用") {
		t.Fatalf("unknown 未说明缺调用引用: %v", e.Unknown)
	}
}

func TestHistoryBasisKeepsBaselineTimesUnknown(t *testing.T) {
	rows := []store.Change{{
		Seq: 1, Kind: "instruction", ID: "i_1", Version: 1,
		Operation: "baseline", At: time.Now(),
	}}
	if first, reason := firstCreatedFromJournal(rows); first != nil || !strings.Contains(reason, "历史基线") {
		t.Fatalf("基线首建时刻 = %v / %q, want unknown", first, reason)
	}
	b := historyBasis{kind: "instruction", createdGap: "只有历史基线，首次创建时刻未知"}
	e := b.entry(rows[0])
	if e.EnteredAt != nil || len(e.Unknown) == 0 {
		t.Fatalf("基线行入账时刻未知但被填了值: %+v", e)
	}
	fb := historyBasis{kind: "fact", createdGap: "只有历史基线，首次创建时刻未知"}
	fe := fb.entry(rows[0])
	if fe.EnteredAt != nil || fe.DeclaredAt != nil || len(fe.Unknown) < 2 {
		t.Fatalf("fact 基线行 = %+v, want 入账/声明时刻均未知", fe)
	}
}

func TestHistoryCursorStaysStableWithTimeBasis(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	fact, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "第一版", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "第二版" }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "第三版" }); err != nil {
		t.Fatal(err)
	}
	first, err := History(s, "fact", fact.ID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" || first.Total != 3 {
		t.Fatalf("first page = %+v", first)
	}
	second, err := History(s, "fact", fact.ID, first.NextCursor, 1)
	if err != nil {
		t.Fatalf("cursor page: %v", err)
	}
	if len(second.History) != 1 || second.Total != first.Total ||
		second.Version != first.Version || !second.HasMore {
		t.Fatalf("第二页 = %+v, want same total/snapshot and has_more", second)
	}
	if second.History[0].Seq == first.History[0].Seq {
		t.Fatalf("游标返回了同一行: %+v", second.History)
	}
	raw := s.History("fact", fact.ID)
	if len(raw) != 3 || first.History[0].Seq != raw[0].Seq || !first.History[0].At.Equal(raw[0].At) ||
		first.History[0].Operation != raw[0].Operation || string(first.History[0].Value) != string(raw[0].Value) {
		t.Fatalf("历史行被改写: entry=%+v raw=%+v", first.History[0], raw[0])
	}
}

func containsReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if strings.Contains(r, want) {
			return true
		}
	}
	return false
}

func writeRunJournal(t *testing.T, dataDir, runID string, rows ...map[string]any) {
	t.Helper()
	dir := filepath.Join(dataDir, "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, runID+".jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
