package api

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestStructuredCorrectionUpdatesKindAndTitle(t *testing.T) {
	f := newDeclarationFixture(t)
	first := f.declare(t, map[string]any{"kind": "note", "title": "旧标题", "summary": "初稿"})
	factID, _ := first["fact_id"].(string)
	before, ok := f.server.Store.FactByID(factID)
	if !ok || before.Kind != "note" || before.Title != "旧标题" {
		t.Fatalf("created fact = %+v", before)
	}

	titled := f.declare(t, map[string]any{"kind": "note", "title": "新标题", "summary": "初稿"})
	afterTitle, _ := f.server.Store.FactByID(factID)
	if titled["changed"] != true || afterTitle.Title != "新标题" || afterTitle.Kind != "note" {
		t.Fatalf("title correction = %+v fact=%+v", titled, afterTitle)
	}
	if afterTitle.ClaimVersion != before.ClaimVersion || afterTitle.ClaimHash != before.ClaimHash {
		t.Fatalf("title-only correction moved the claim: v%d/%s -> v%d/%s",
			before.ClaimVersion, before.ClaimHash[:8], afterTitle.ClaimVersion, afterTitle.ClaimHash[:8])
	}

	kinded := f.declare(t, map[string]any{"kind": "vuln", "title": "新标题", "summary": "初稿"})
	afterKind, _ := f.server.Store.FactByID(factID)
	if kinded["changed"] != true || afterKind.Kind != "vuln" || afterKind.Title != "新标题" {
		t.Fatalf("kind correction = %+v fact=%+v", kinded, afterKind)
	}
	if afterKind.ClaimVersion != before.ClaimVersion+1 || afterKind.ClaimHash == before.ClaimHash {
		t.Fatalf("kind correction did not reopen the claim: v%d/%s -> v%d/%s",
			before.ClaimVersion, before.ClaimHash[:8], afterKind.ClaimVersion, afterKind.ClaimHash[:8])
	}
}

func TestStructuredNullableEvidenceCorrectionKeepsExistingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra map[string]any
	}{
		{"omitted", nil},
		{"null", map[string]any{"evidence": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeclarationFixture(t)
			if err := os.WriteFile(filepath.Join(f.work, "proof.txt"), []byte("raw proof"), 0o600); err != nil {
				t.Fatal(err)
			}
			first := f.declare(t, map[string]any{
				"evidence": []string{"proof.txt"}, "claim_form": "observation", "severity": "high",
			})
			factID, _ := first["fact_id"].(string)
			before, _ := f.server.Store.FactByID(factID)
			if len(before.EvidenceIDs) != 1 {
				t.Fatalf("initial evidence = %v", before.EvidenceIDs)
			}
			body := map[string]any{"summary": "更正后的摘要"}
			for k, v := range tc.extra {
				body[k] = v
			}
			second := f.declare(t, body)
			after, _ := f.server.Store.FactByID(factID)
			if second["changed"] != true || after.Summary != "更正后的摘要" || after.ClaimVersion != before.ClaimVersion+1 {
				t.Fatalf("correction = %+v fact=%+v", second, after)
			}
			if len(after.EvidenceIDs) != 1 || after.EvidenceIDs[0] != before.EvidenceIDs[0] {
				t.Fatalf("%s evidence cleared: %v -> %v", tc.name, before.EvidenceIDs, after.EvidenceIDs)
			}
			if after.ClaimForm != model.ClaimFormObservation || after.Severity != model.SeverityHigh {
				t.Fatalf("%s metadata lost: form=%q severity=%q", tc.name, after.ClaimForm, after.Severity)
			}
		})
	}
}

func TestStructuredExplicitEmptyEvidenceCorrectionClearsExistingEvidence(t *testing.T) {
	f := newDeclarationFixture(t)
	if err := os.WriteFile(filepath.Join(f.work, "proof.txt"), []byte("raw proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := f.declare(t, map[string]any{"evidence": []string{"proof.txt"}})
	factID, _ := first["fact_id"].(string)
	before, _ := f.server.Store.FactByID(factID)
	if len(before.EvidenceIDs) != 1 {
		t.Fatalf("initial evidence = %v", before.EvidenceIDs)
	}
	second := f.declare(t, map[string]any{"evidence": []string{}})
	after, _ := f.server.Store.FactByID(factID)
	if second["changed"] != true || len(after.EvidenceIDs) != 0 || after.ClaimVersion != before.ClaimVersion+1 {
		t.Fatalf("explicit empty evidence = %+v fact=%+v", second, after)
	}
}

func TestStructuredExplicitNullAndEmptyClearSeverityAndBasis(t *testing.T) {
	f := newDeclarationFixture(t)
	first := f.declare(t, map[string]any{"severity": "high", "severity_basis": "scanner: template #42"})
	factID, _ := first["fact_id"].(string)
	before, _ := f.server.Store.FactByID(factID)
	if before.Severity != model.SeverityHigh || before.SeverityBasis == "" {
		t.Fatalf("initial labels = %q/%q", before.Severity, before.SeverityBasis)
	}
	cleared := f.declare(t, map[string]any{"severity": nil, "severity_basis": ""})
	after, _ := f.server.Store.FactByID(factID)
	if cleared["changed"] != true || after.Severity != "" || after.SeverityBasis != "" {
		t.Fatalf("explicit clear = %+v fact=%+v", cleared, after)
	}
	f.declare(t, map[string]any{"summary": "只改摘要"})
	omitted, _ := f.server.Store.FactByID(factID)
	if omitted.Severity != "" || omitted.SeverityBasis != "" {
		t.Fatalf("omission revived labels = %q/%q", omitted.Severity, omitted.SeverityBasis)
	}
}

func TestOwnedStructuredDeclarationRejectsRevokedRunBeforeLedgerWrites(t *testing.T) {
	f := newDeclarationFixture(t)
	if err := os.WriteFile(filepath.Join(f.work, "proof.txt"), []byte("raw proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status, r.CancelCause = model.RunCanceled, model.CancelCauseOperator
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Store.SettleIntentForRun(f.intent.ID, f.run.ID, model.RunCanceled, model.CancelCauseOperator); err != nil {
		t.Fatal(err)
	}
	df := ledger.DeclaredFact{
		Kind: "vuln", Title: "迟到的声明", Summary: "late", DeclarationID: "late-1",
		EvidenceRaw: []byte(`["proof.txt"]`), Evidence: []string{"proof.txt"},
	}
	if _, _, _, err := f.server.Ingest.DeclareStructuredOwned(f.run.ID, f.intent.ID, f.run.Generation, f.server.CaseRoot, f.work, df); !errors.Is(err, store.ErrRunNotCurrent) {
		t.Fatalf("late declaration error = %v, want ErrRunNotCurrent", err)
	}
	if got := len(f.server.Store.ListFacts(f.intent.ID, 0)); got != 0 {
		t.Fatalf("late declaration wrote %d facts", got)
	}
	if got := len(f.server.Store.Evidence()); got != 0 {
		t.Fatalf("late declaration wrote %d evidence rows", got)
	}
}
