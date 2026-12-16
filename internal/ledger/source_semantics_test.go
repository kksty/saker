package ledger

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A correction line that omits confidence/proof is not proof the earlier
// declaration became unknown: the stored value and its provenance stay, only
// the claim content that actually changed starts a new version.
func TestApplyDeclarationPreservesOmittedConfidenceAndProof(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)

	line := applyLine("obs-preserve", "第一版", 0)
	line.Confidence = "inferred"
	line.Proof = "static"
	first, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(first.FactID)
	if before.DeclaredConfidence != "inferred" || before.Proof != "static" ||
		before.ConfidenceSource != model.ValueSourceDeclared || before.ProofSource != model.ValueSourceDeclared {
		t.Fatalf("initial declaration = base %q/%q proof %q/%q",
			before.DeclaredConfidence, before.ConfidenceSource, before.Proof, before.ProofSource)
	}

	// Same identity, changed summary, no confidence/proof repeated.
	correction := applyLine("obs-preserve", "第二版", 0)
	correction.Confidence = ""
	correction.Proof = ""
	if _, err := ApplyDeclaration(st, "in_1", run.ID, correction, nil); err != nil {
		t.Fatal(err)
	}
	after, _ := st.FactByID(first.FactID)
	if after.Summary != "第二版" {
		t.Fatalf("summary correction did not land: %q", after.Summary)
	}
	if after.DeclaredConfidence != "inferred" || after.Proof != "static" ||
		after.ConfidenceSource != model.ValueSourceDeclared || after.ProofSource != model.ValueSourceDeclared {
		t.Fatalf("omission erased or downgraded the declaration: base %q/%q proof %q/%q",
			after.DeclaredConfidence, after.ConfidenceSource, after.Proof, after.ProofSource)
	}
	if after.ClaimVersion != before.ClaimVersion+1 {
		t.Fatalf("summary correction version = v%d, want v%d", after.ClaimVersion, before.ClaimVersion+1)
	}
}

// A legacy row has a non-empty value but no source marker. A correction that
// omits the field keeps it legacy; a later line that explicitly names the same
// value upgrades only the provenance, without changing claim_hash/version or
// invalidating a review bound to the assertion.
func TestApplyDeclarationLegacyProvenanceAndExplicitUpgrade(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "旧行", Summary: "旧正文",
		DeclaredConfidence: "observed", Proof: "dynamic",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a row written before the source fields existed: same stored
	// values, no provenance marker, same claim hash.
	if _, err := st.UpdateFact(f.ID, func(row *model.Fact) {
		row.ConfidenceSource, row.ProofSource = "", ""
	}); err != nil {
		t.Fatal(err)
	}
	legacy, _ := st.FactByID(f.ID)
	if legacy.ClaimVersion != 1 || legacy.ConfidenceState() != model.ValueStateLegacyUnrecorded ||
		legacy.ProofState() != model.ValueStateLegacyUnrecorded {
		t.Fatalf("legacy row state = v%d %q/%q", legacy.ClaimVersion, legacy.ConfidenceState(), legacy.ProofState())
	}
	review, err := st.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "pass", VerifierRun: "run-proof",
		ClaimVersion: legacy.ClaimVersion, ClaimHash: legacy.ClaimHash,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A row written through the declaration channel with a legacy-compatible
	// value, then stripped of its provenance marker to simulate an old record.
	line2 := applyLine("legacy-2", "旧正文", 0)
	line2.DeclarationID = "legacy-2"
	line2.Title = "旧行二"
	res, err := ApplyDeclaration(st, "in_1", run.ID, line2, nil)
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := st.FactByID(res.FactID)
	if _, err := st.UpdateFact(f2.ID, func(row *model.Fact) {
		row.ConfidenceSource, row.ProofSource = "", ""
	}); err != nil {
		t.Fatal(err)
	}
	// Omission keeps both the legacy value and its unknown provenance.
	omitted := applyLine("legacy-2", "旧正文", 0)
	omitted.DeclarationID = "legacy-2"
	omitted.Title = "旧行二"
	omitted.Confidence, omitted.Proof = "", ""
	if _, err := ApplyDeclaration(st, "in_1", run.ID, omitted, nil); err != nil {
		t.Fatal(err)
	}
	stillLegacy, _ := st.FactByID(f2.ID)
	if stillLegacy.DeclaredConfidence != "observed" || stillLegacy.Proof != "dynamic" ||
		stillLegacy.ConfidenceSource != "" || stillLegacy.ProofSource != "" ||
		stillLegacy.ConfidenceState() != model.ValueStateLegacyUnrecorded {
		t.Fatalf("omission broke legacy row: base %q/%q proof %q/%q state %q",
			stillLegacy.DeclaredConfidence, stillLegacy.ConfidenceSource, stillLegacy.Proof,
			stillLegacy.ProofSource, stillLegacy.ConfidenceState())
	}
	if stillLegacy.ClaimVersion != f2.ClaimVersion || stillLegacy.ClaimHash != f2.ClaimHash {
		t.Fatalf("omitted correction changed a legacy claim: v%d→v%d", f2.ClaimVersion, stillLegacy.ClaimVersion)
	}
	// Record a review on the legacy state; the next hash must stay identical.
	f2 = stillLegacy
	review2, err := st.ReviewFact(model.Review{
		FactID: f2.ID, Verdict: "pass", VerifierRun: "run-proof-2",
		ClaimVersion: f2.ClaimVersion, ClaimHash: f2.ClaimHash,
	})
	if err != nil {
		t.Fatal(err)
	}
	explicit := applyLine("legacy-2", "旧正文", 0)
	explicit.DeclarationID = "legacy-2"
	explicit.Title = "旧行二"
	explicit.Confidence, explicit.Proof = "observed", "dynamic"
	if _, err := ApplyDeclaration(st, "in_1", run.ID, explicit, nil); err != nil {
		t.Fatal(err)
	}
	upgraded, _ := st.FactByID(f2.ID)
	if upgraded.ClaimVersion != f2.ClaimVersion || upgraded.ClaimHash != f2.ClaimHash {
		t.Fatalf("provenance-only update changed the claim: v%d→v%d", f2.ClaimVersion, upgraded.ClaimVersion)
	}
	if upgraded.ConfidenceSource != model.ValueSourceDeclared || upgraded.ProofSource != model.ValueSourceDeclared {
		t.Fatalf("explicit re-declaration did not record provenance: %q/%q", upgraded.ConfidenceSource, upgraded.ProofSource)
	}
	if got, ok := model.CurrentProof(upgraded, st.Reviews(upgraded.ID)); !ok || got.ID != review2.ID {
		t.Fatalf("provenance-only update invalidated the review: %+v %v", got, ok)
	}
	if got, ok := model.CurrentProof(legacy, st.Reviews(legacy.ID)); !ok || got.ID != review.ID {
		t.Fatalf("legacy row review unexpectedly lost: %+v %v", got, ok)
	}
}

// The file channel normalizes explicit values (trim/lowercase), keeps omitted
// ones empty, and reports unknown values instead of rewriting them to
// observed/dynamic.
func TestReadDeclaredSourceNormalizationAndWarnings(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"规范值","declaration_id":"d-norm","confidence":" Inferred ","proof":" Static "}
{"kind":"vuln","title":"拼错值","declaration_id":"d-bad","confidence":"guess","proof":"statc"}
{"kind":"note","title":"省略值","declaration_id":"d-omit"}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 3 {
		t.Fatalf("facts = %+v", d.Facts)
	}
	if d.Facts[0].Confidence != "inferred" || d.Facts[0].Proof != "static" {
		t.Fatalf("normalized values = %q/%q", d.Facts[0].Confidence, d.Facts[0].Proof)
	}
	if d.Facts[1].Confidence != "" || d.Facts[1].Proof != "" {
		t.Fatalf("unknown values became %q/%q", d.Facts[1].Confidence, d.Facts[1].Proof)
	}
	if d.Facts[2].Confidence != "" || d.Facts[2].Proof != "" {
		t.Fatalf("omitted values became %q/%q", d.Facts[2].Confidence, d.Facts[2].Proof)
	}
	warnings := strings.Join(d.Warnings, " ")
	for _, want := range []string{`confidence "guess"`, `proof "statc"`} {
		if !strings.Contains(warnings, want) {
			t.Fatalf("warning missing %q: %v", want, d.Warnings)
		}
	}
}

// Within one batch the later line supersedes the earlier one, but omitting
// confidence/proof on that later line does not discard what the earlier line of
// the same batch declared.
func TestSupersedingLineCarriesOmittedConfidenceAndProof(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"同ID","declaration_id":"d-carry","summary":"一","confidence":"inferred","proof":"static"}`+"\n"+
			`{"kind":"vuln","title":"同ID","declaration_id":"d-carry","summary":"二"}`+"\n")
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 {
		t.Fatalf("facts = %+v", d.Facts)
	}
	f := d.Facts[0]
	if f.Summary != "二" || f.Confidence != "inferred" || f.Proof != "static" {
		t.Fatalf("superseding line = summary %q base %q proof %q", f.Summary, f.Confidence, f.Proof)
	}
}

// claim_form is part of the claim hash: declaring an explicit observation on a
// row that only had an empty/undeclared form starts a new assertion version
// (the old empty value was not evidence that the writer meant observation).
// Omission on a later line still keeps whatever form was already declared.
func TestExplicitObservationOverUndeclaredStartsNewVersion(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-form", "同一正文", 0)
	line.ClaimForm = ""
	first, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(first.FactID)
	if before.ClaimForm != "" {
		t.Fatalf("undeclared form was backfilled as %q", before.ClaimForm)
	}

	line.ClaimForm = model.ClaimFormObservation
	if _, err := ApplyDeclaration(st, "in_1", run.ID, line, nil); err != nil {
		t.Fatal(err)
	}
	after, _ := st.FactByID(first.FactID)
	if after.ClaimForm != model.ClaimFormObservation || after.ClaimVersion != before.ClaimVersion+1 ||
		after.ClaimHash == before.ClaimHash {
		t.Fatalf("explicit observation over undeclared = form %q v%d→v%d hash %s→%s",
			after.ClaimForm, before.ClaimVersion, after.ClaimVersion, before.ClaimHash[:8], after.ClaimHash[:8])
	}
	// A further omission keeps the recorded form.
	correction := applyLine("obs-form", "更正正文", 0)
	correction.ClaimForm = ""
	if _, err := ApplyDeclaration(st, "in_1", run.ID, correction, nil); err != nil {
		t.Fatal(err)
	}
	kept, _ := st.FactByID(first.FactID)
	if kept.ClaimForm != model.ClaimFormObservation {
		t.Fatalf("omission erased the declared form: %q", kept.ClaimForm)
	}
}
