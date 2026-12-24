package retrieval

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func factVersionTestStore(t *testing.T) (*store.Store, model.Fact, string, string) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	e1, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/old.txt", Name: "old.txt"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/new.txt", Name: "new.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "v1 title", Summary: "old summary", Doc: "old doc",
		Origin: model.OriginDeclared, EvidenceIDs: []string{e1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, f, e1.ID, e2.ID
}

func TestReadFactVersionSelectsHistoricalRows(t *testing.T) {
	s, f, e1, e2 := factVersionTestStore(t)
	_, v1Record, _ := s.FactVersion(f.ID)
	if _, err := s.UpdateFact(f.ID, func(cur *model.Fact) { cur.Title = "v1 title edited" }); err != nil {
		t.Fatal(err)
	}
	_, v1TitleRecord, _ := s.FactVersion(f.ID)
	if _, err := s.UpdateFact(f.ID, func(cur *model.Fact) {
		cur.Title, cur.Summary, cur.Doc, cur.EvidenceIDs = "v2 title", "new summary", "new doc", []string{e2}
	}); err != nil {
		t.Fatal(err)
	}
	_, v2Record, _ := s.FactVersion(f.ID)
	if _, err := s.WithdrawFact(f.ID, "operator", "", "wrong observation"); err != nil {
		t.Fatal(err)
	}
	_, withdrawnRecord, _ := s.FactVersion(f.ID)
	if withdrawnRecord <= v2Record || v2Record <= v1TitleRecord {
		t.Fatalf("record versions did not advance: v1title=%d v2=%d withdrawn=%d", v1TitleRecord, v2Record, withdrawnRecord)
	}

	current, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID})
	if err != nil {
		t.Fatal(err)
	}
	if current.Historical || current.Selection != FactSelectionCurrent || current.Fact.Withdrawn() != true ||
		current.ClaimVersion != 2 || current.RecordVersion != withdrawnRecord || current.CurrentRecordVersion != withdrawnRecord {
		t.Fatalf("current read = %+v", current)
	}

	sameClaim, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(2)})
	if err != nil {
		t.Fatal(err)
	}
	if sameClaim.Historical || sameClaim.Fact.Withdrawn() != true || sameClaim.RecordVersion != withdrawnRecord ||
		sameClaim.Selection != FactSelectionClaimVersion || sameClaim.RequestedClaimVersion == nil || *sameClaim.RequestedClaimVersion != 2 {
		t.Fatalf("current-claim selection = %+v", sameClaim)
	}

	old, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(1)})
	if err != nil {
		t.Fatal(err)
	}
	if !old.Historical || old.Selection != FactSelectionClaimVersion || old.ClaimVersion != 1 || old.RecordVersion != v1TitleRecord ||
		old.Fact.Title != "v1 title edited" || old.Fact.Summary != "old summary" || old.Fact.Doc != "old doc" ||
		len(old.Fact.EvidenceIDs) != 1 || old.Fact.EvidenceIDs[0] != e1 || old.Fact.Withdrawn() ||
		old.CurrentClaimVersion != 2 || old.CurrentRecordVersion != withdrawnRecord || old.ClaimHash != old.Fact.ClaimHash {
		t.Fatalf("claim v1 read = %+v (fact=%+v)", old, old.Fact)
	}

	preWithdraw, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID, RecordVersion: uint64Ptr(v2Record)})
	if err != nil {
		t.Fatal(err)
	}
	if !preWithdraw.Historical || preWithdraw.Selection != FactSelectionRecordVersion || preWithdraw.ClaimVersion != 2 ||
		preWithdraw.RecordVersion != v2Record || preWithdraw.Fact.Title != "v2 title" || preWithdraw.Fact.Doc != "new doc" ||
		preWithdraw.Fact.Withdrawn() || len(preWithdraw.Fact.EvidenceIDs) != 1 || preWithdraw.Fact.EvidenceIDs[0] != e2 ||
		preWithdraw.RequestedRecordVersion == nil || *preWithdraw.RequestedRecordVersion != v2Record {
		t.Fatalf("pre-withdrawal record read = %+v (fact=%+v)", preWithdraw, preWithdraw.Fact)
	}

	oldRecord, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID, RecordVersion: uint64Ptr(v1Record)})
	if err != nil {
		t.Fatal(err)
	}
	if oldRecord.Fact.Title != "v1 title" || oldRecord.ClaimVersion != 1 || !oldRecord.Historical {
		t.Fatalf("pre-title record = %+v", oldRecord)
	}

	currentRecord, err := ReadFactVersion(s, FactVersionQuery{ID: f.ID, RecordVersion: uint64Ptr(withdrawnRecord)})
	if err != nil {
		t.Fatal(err)
	}
	if currentRecord.Historical || currentRecord.Fact.Withdrawn() != true || currentRecord.Selection != FactSelectionRecordVersion {
		t.Fatalf("current record selection = %+v", currentRecord)
	}
}

func TestReadFactVersionRejectsUnknownAndInvalid(t *testing.T) {
	s, f, _, _ := factVersionTestStore(t)
	for _, tc := range []struct {
		name string
		q    FactVersionQuery
		want error
	}{
		{"zero claim", FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(0)}, ErrFactVersionInvalid},
		{"zero record", FactVersionQuery{ID: f.ID, RecordVersion: uint64Ptr(0)}, ErrFactVersionInvalid},
		{"both", FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(1), RecordVersion: uint64Ptr(1)}, ErrFactVersionInvalid},
		{"future claim", FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(2)}, ErrFactVersionNotFound},
		{"unknown claim gap", FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(9)}, ErrFactVersionNotFound},
		{"missing claim", FactVersionQuery{ID: f.ID, ClaimVersion: uint64Ptr(99)}, ErrFactVersionNotFound},
		{"unknown record", FactVersionQuery{ID: f.ID, RecordVersion: uint64Ptr(99)}, ErrFactVersionNotFound},
		{"missing fact", FactVersionQuery{ID: "f_missing", ClaimVersion: uint64Ptr(1)}, ErrFactNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadFactVersion(s, tc.q)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func uint64Ptr(v uint64) *uint64 { return &v }
