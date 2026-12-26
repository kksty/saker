package store

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestAddFactKeepsDeclaredBaseWithoutDefault(t *testing.T) {
	s := open(t)
	cases := []struct{ in, want, source string }{
		{"", "", ""},
		{"observed", "observed", model.ValueSourceDeclared},
		{"inferred", "inferred", model.ValueSourceDeclared},
	}
	for _, tc := range cases {
		f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "row-" + tc.in, DeclaredConfidence: tc.in})
		if err != nil {
			t.Fatal(err)
		}
		if f.DeclaredConfidence != tc.want {
			t.Fatalf("declared %q stored as %q, want %q", tc.in, f.DeclaredConfidence, tc.want)
		}
		if f.ConfidenceSource != tc.source {
			t.Fatalf("declared %q source = %q, want %q", tc.in, f.ConfidenceSource, tc.source)
		}
		if f.Assumption() != (tc.want == "inferred") {
			t.Fatalf("assumption = %v for base %q", f.Assumption(), f.DeclaredConfidence)
		}
	}
	emptyProof, err := s.AddFact(model.Fact{Kind: "vuln", Title: "no proof"})
	if err != nil {
		t.Fatal(err)
	}
	if emptyProof.Proof != "" || emptyProof.ProofState() != model.ValueStateNotRecorded {
		t.Fatalf("omitted proof became %q / %q", emptyProof.Proof, emptyProof.ProofState())
	}
	static, err := s.AddFact(model.Fact{Kind: "vuln", Title: "static proof", Proof: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if static.Proof != "static" || static.ProofSource != model.ValueSourceDeclared || static.ProofState() != model.ValueStateDeclared {
		t.Fatalf("explicit static proof = %q source=%q state=%q", static.Proof, static.ProofSource, static.ProofState())
	}
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "born dead", ClaimVersion: 9,
		RetractedBy: "forger", RetractionReason: "smuggled", RetractedClaimVersion: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.Withdrawn() || f.RetractedBy != "" || f.RetractionReason != "" || f.RetractedClaimVersion != 0 {
		t.Fatalf("a new row was born withdrawn: %+v", f)
	}
	if f.ClaimVersion != 1 {
		t.Fatalf("a new row started at v%d, want v1", f.ClaimVersion)
	}
}

func TestUpdateFactDoesNotDefaultOrRelabelLegacyValues(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "空值行", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UpdateFact(f.ID, func(row *model.Fact) { row.Summary = "改正文" })
	if err != nil {
		t.Fatal(err)
	}
	if got.DeclaredConfidence != "" || got.ConfidenceSource != "" ||
		got.Proof != "" || got.ProofSource != "" {
		t.Fatalf("update defaulted empty values: base %q/%q proof %q/%q",
			got.DeclaredConfidence, got.ConfidenceSource, got.Proof, got.ProofSource)
	}
	legacy, err := s.AddFact(model.Fact{Kind: "vuln", Title: "旧行", DeclaredConfidence: "observed", Proof: "dynamic"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(legacy.ID, func(row *model.Fact) {
		row.ConfidenceSource, row.ProofSource = "", ""
	}); err != nil {
		t.Fatal(err)
	}
	legacy, _ = s.FactByID(legacy.ID)
	renamed, err := s.UpdateFact(legacy.ID, func(row *model.Fact) { row.Title = "改名" })
	if err != nil {
		t.Fatal(err)
	}
	if renamed.ConfidenceSource != "" || renamed.ProofSource != "" ||
		renamed.ConfidenceState() != model.ValueStateLegacyUnrecorded {
		t.Fatalf("bookkeeping update relabelled a legacy row: %+v", renamed)
	}
	changed, err := s.UpdateFact(legacy.ID, func(row *model.Fact) {
		row.DeclaredConfidence = "inferred"
		row.Proof = "static"
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.DeclaredConfidence != "inferred" || changed.ConfidenceSource != model.ValueSourceDeclared ||
		changed.Proof != "static" || changed.ProofSource != model.ValueSourceDeclared {
		t.Fatalf("explicit value change did not mark provenance: %+v", changed)
	}
}

func TestLegacySourceFieldsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "旧行", DeclaredConfidence: "observed", Proof: "dynamic",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(f.ID, func(row *model.Fact) {
		row.ConfidenceSource, row.ProofSource = "", ""
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.FactByID(f.ID)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, ok := reopened.FactByID(f.ID)
	if !ok {
		t.Fatal("fact vanished on reopen")
	}
	if after.DeclaredConfidence != "observed" || after.Proof != "dynamic" ||
		after.ConfidenceSource != "" || after.ProofSource != "" {
		t.Fatalf("reopen rewrote legacy values: %+v", after)
	}
	if after.ClaimVersion != before.ClaimVersion || after.ClaimHash != before.ClaimHash {
		t.Fatalf("reopen changed the claim: v%d → v%d", before.ClaimVersion, after.ClaimVersion)
	}
	if after.ConfidenceState() != model.ValueStateLegacyUnrecorded || after.ProofState() != model.ValueStateLegacyUnrecorded {
		t.Fatalf("reopened state = %q/%q, want legacy_unrecorded", after.ConfidenceState(), after.ProofState())
	}
}

func TestBookkeepingWriteKeepsWithdrawal(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{Kind: "note", Title: "原始观察", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := s.WithdrawFact(f.ID, "operator", "r_1", "判断不成立")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UpdateFact(f.ID, func(row *model.Fact) { row.Title = "改个显示名" })
	if err != nil {
		t.Fatal(err)
	}
	if !got.Withdrawn() || got.RetractedBy != "operator" || got.RetractionReason != "判断不成立" {
		t.Fatalf("bookkeeping write cleared the withdrawal: %+v", got)
	}
	if got.ClaimVersion != withdrawn.ClaimVersion || got.ClaimHash != withdrawn.ClaimHash {
		t.Fatalf("bookkeeping write moved the claim: v%d -> v%d", withdrawn.ClaimVersion, got.ClaimVersion)
	}
}

func TestSeverityBasisPersistsUpdatesRecordVersionAndKeepsClaim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "未判级观察", SeverityBasis: "scanner: template #42"})
	if err != nil {
		t.Fatal(err)
	}
	first, ok := s.FactHistorySnapshot(f.ID)
	if !ok || first.Fact.SeverityBasis != "scanner: template #42" || first.Fact.Severity != "" {
		t.Fatalf("created fact = %+v", first)
	}
	updated, err := s.UpdateFact(f.ID, func(row *model.Fact) {
		row.SeverityBasis = "verified impact: order export"
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.SeverityBasis != "verified impact: order export" || updated.Severity != "" ||
		updated.ClaimVersion != first.Fact.ClaimVersion || updated.ClaimHash != first.Fact.ClaimHash {
		t.Fatalf("basis update moved the claim or invented a grade: %+v", updated)
	}
	second, ok := s.FactHistorySnapshot(f.ID)
	if !ok || second.RecordVersion != first.RecordVersion+1 {
		t.Fatalf("record version after update = %d, want %d", second.RecordVersion, first.RecordVersion+1)
	}
	if len(second.Changes) < 2 {
		t.Fatalf("history = %+v", second.Changes)
	}
	var before, after model.Fact
	if err := json.Unmarshal(second.Changes[0].Value, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(second.Changes[len(second.Changes)-1].Value, &after); err != nil {
		t.Fatal(err)
	}
	if before.SeverityBasis != "scanner: template #42" || after.SeverityBasis != "verified impact: order export" {
		t.Fatalf("history basis rows = %q -> %q", before.SeverityBasis, after.SeverityBasis)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, ok := reopened.FactByID(f.ID)
	if !ok || got.SeverityBasis != "verified impact: order export" || got.Severity != "" ||
		got.ClaimVersion != first.Fact.ClaimVersion || got.ClaimHash != first.Fact.ClaimHash {
		t.Fatalf("reopened fact = %+v", got)
	}
}
