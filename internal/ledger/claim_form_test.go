package ledger

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// ClaimForm must survive the one identity-based upsert. The same observation
// (same summary) re-declared with a different form updates that row instead of
// creating a second fact, and the stored value is the last declared one. The
// failure this prevents: a writer first records an observation, then learns it
// was only a hypothesis, and the ledger keeps rendering it as fact.
func TestApplyDeclarationKeepsClaimForm(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)

	line := applyLine("obs-form", "同一摘要", 0)
	var factID string
	for _, form := range []string{model.ClaimFormObservation, model.ClaimFormGeneralization, model.ClaimFormHypothesis} {
		line.ClaimForm = form
		res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
		if err != nil {
			t.Fatalf("%s: %v", form, err)
		}
		if factID == "" {
			factID = res.FactID
		} else if res.FactID != factID {
			t.Fatalf("a form change created a second fact: %s → %s", factID, res.FactID)
		}
		f, ok := st.FactByID(res.FactID)
		if !ok {
			t.Fatalf("%s: fact not stored", form)
		}
		if f.ClaimForm != form {
			t.Fatalf("stored form = %q, want %q", f.ClaimForm, form)
		}
		if f.Summary != "同一摘要" {
			t.Fatalf("%s: summary changed: %q", form, f.Summary)
		}
	}
}

// The file channel normalises the declared form and rejects an unknown one by
// dropping the whole line. Silently reading "guess" as observation is the
// failure mode this rule exists to stop: an unfounded guess must not gain the
// default authority of an observation.
func TestFileChannelClaimFormRules(t *testing.T) {
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"泛化","declaration_id":"d_gen","claim_form":"  Generalization  ",`+
			`"summary":"两条条件得到同一结论"}`+"\n"+
			`{"kind":"note","title":"坏形态","declaration_id":"d_bad","claim_form":"guess"}`+"\n")

	decl, err := ReadDeclared(caseRoot, workDir)
	if err != nil {
		t.Fatal(err)
	}
	if decl.Bad != 1 || len(decl.Facts) != 1 {
		t.Fatalf("bad = %d facts = %d, want the unknown form rejected and the valid line kept", decl.Bad, len(decl.Facts))
	}
	if got := decl.Facts[0].ClaimForm; got != model.ClaimFormGeneralization {
		t.Fatalf("stored form = %q, want lowercased generalization", got)
	}
	if len(decl.Warnings) == 0 || !strings.Contains(decl.Warnings[0], "claim_form") {
		t.Fatalf("warnings = %v, want a claim_form reason", decl.Warnings)
	}
}

// The structured channel applies the same rule as the file channel: one
// normalisation, two transports. A value outside the enum is a 422-style
// invalid declaration, never a silent observation.
func TestStructuredClaimFormRules(t *testing.T) {
	valid := DeclaredFact{Kind: "note", Title: "泛化", DeclarationID: "d_gen", ClaimForm: "  HYPOTHESIS "}
	if warnings, err := NormalizeStructured(&valid, "", ""); err != nil {
		t.Fatalf("valid form rejected: %v (%v)", err, warnings)
	}
	if valid.ClaimForm != model.ClaimFormHypothesis {
		t.Fatalf("normalized form = %q", valid.ClaimForm)
	}

	invalid := DeclaredFact{Kind: "note", Title: "坏形态", DeclarationID: "d_bad", ClaimForm: "guess"}
	_, err := NormalizeStructured(&invalid, "", "")
	if err == nil || !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("unknown form accepted: %v", err)
	}
	if !strings.Contains(err.Error(), "claim_form") {
		t.Fatalf("error does not name the field: %v", err)
	}
}

// An omitted form is an undeclared line and must stay empty on the row: neither
// the write path nor a read helper may turn it into observation.
func TestOmittedClaimFormStaysEmpty(t *testing.T) {
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"旧行","declaration_id":"d_old","summary":"未声明形态"}`+"\n")

	decl, err := ReadDeclared(caseRoot, workDir)
	if err != nil {
		t.Fatal(err)
	}
	if decl.Bad != 0 || len(decl.Facts) != 1 {
		t.Fatalf("bad = %d facts = %d", decl.Bad, len(decl.Facts))
	}
	if got := decl.Facts[0].ClaimForm; got != "" {
		t.Fatalf("omitted form was backfilled as %q", got)
	}
	if got := (model.Fact{ClaimForm: decl.Facts[0].ClaimForm}).ClaimForm; got != "" {
		t.Fatalf("empty form reads as %q, want undeclared", got)
	}
}
