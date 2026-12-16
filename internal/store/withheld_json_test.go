package store

import (
	"encoding/json"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A session read must not turn withheld rows into normal empty records. This
// pins the four cases the reading experiment had to separate: a real empty
// summary, a changed assertion, a withdrawn row, and a row missing from the
// current ledger. Failure mode: zero claim_version / created_at and empty
// fields made all four look like "this record has no content".
func TestWithheldProjectionJSONKeepsIdentityAndState(t *testing.T) {
	s := open(t)
	kept, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "正常空摘要", Summary: "", Origin: model.OriginDeclared})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "已撤回", Summary: "旧正文 B", Origin: model.OriginDeclared})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "已更正", Summary: "旧正文 C", Origin: model.OriginDeclared})
	if err != nil {
		t.Fatal(err)
	}
	rows := []model.Fact{
		kept,
		gone,
		moved,
		{ID: "f_missing", Kind: "vuln", IntentID: "in_1", Title: "已消失", Summary: "旧正文 D", ClaimVersion: 1, ClaimHash: "hash-gone"},
	}
	if _, err := s.WithdrawFact(gone.ID, "operator", "", "不是真实观察"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(moved.ID, func(f *model.Fact) { f.Summary = "新正文 C" }); err != nil {
		t.Fatal(err)
	}
	s.ProjectSessionFacts(rows)

	object := func(i int) map[string]any {
		t.Helper()
		raw, err := json.Marshal(rows[i])
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	normal := object(0)
	if normal["id"] != kept.ID || normal["title"] != "正常空摘要" || normal["claim_version"] != float64(1) || normal["created_at"] == "" {
		t.Fatalf("正常空摘要记录丢了身份字段: %v", normal)
	}
	if summary, ok := normal["summary"]; !ok || summary != "" {
		t.Fatalf("正常空摘要被当成占位隐藏: %v", normal)
	}
	if _, ok := normal["withheld"]; ok {
		t.Fatalf("正常记录携带了 withheld: %v", normal)
	}

	for i, want := range []string{model.WithheldWithdrawn, model.WithheldAssertionChanged, model.WithheldMissing} {
		row := object(i + 1)
		withheld, ok := row["withheld"].(map[string]any)
		if !ok || withheld["reason"] != want {
			t.Fatalf("row %d withheld = %v, want reason %q", i+1, row["withheld"], want)
		}
		for _, forbidden := range []string{"title", "summary", "claim_version", "claim_hash", "created_at", "doc", "evidence_ids"} {
			if _, exists := row[forbidden]; exists {
				t.Fatalf("row %d leaked %s in withheld projection: %v", i+1, forbidden, row)
			}
		}
		if row["id"] == "" || row["kind"] == "" {
			t.Fatalf("row %d lost identity: %v", i+1, row)
		}
	}
	if _, exists := object(1)["retracted_at"]; !exists {
		t.Fatalf("withdrawn placeholder lost retracted_at: %v", object(1))
	}
	if _, exists := object(2)["retracted_at"]; exists {
		t.Fatalf("changed placeholder invented a withdrawal: %v", object(2))
	}
}
