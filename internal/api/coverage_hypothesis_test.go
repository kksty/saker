package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestCoverageReceiptMarksHypothesisNature(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt",
		Digest: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "推断结论",
		ClaimForm: model.ClaimFormHypothesis, EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	receipt := (&Server{Store: st, DataDir: dir}).coverageReceipt("", []string{fact.ID})
	if len(receipt.Full) != 1 {
		t.Fatalf("hypothesis receipt full = %+v, want the material with its nature shown", receipt.Full)
	}
	item := receipt.Full[0]
	if !item.Assumption || item.AssumptionLabel == "" || item.ClaimForm != model.ClaimFormHypothesis {
		t.Fatalf("hypothesis receipt item lost its nature: %+v", item)
	}
	if !strings.Contains(item.Reason, "假设（推断）") || !strings.Contains(item.Reason, "不是已观察到的结果") {
		t.Fatalf("hypothesis receipt reason = %q, want explicit assumption boundary", item.Reason)
	}
}
