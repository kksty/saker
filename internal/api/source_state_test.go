package api

// Model-visible reads must distinguish an explicitly declared confidence/proof
// from a legacy compatibility default and from an omitted value. The raw
// stored source fields are optional; the derived states are always derived
// from (value, source) and never written back to the ledger.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestSourceStateReadProjection(t *testing.T) {
	explicit := model.Fact{
		ID: "f_explicit", Kind: "vuln", Title: "显式声明",
		DeclaredConfidence: "observed", ConfidenceSource: model.ValueSourceDeclared,
		Proof: "dynamic", ProofSource: model.ValueSourceDeclared,
		ClaimForm: model.ClaimFormObservation,
		Severity:  "critical", SourceRef: "report:r_1#f_1",
	}
	legacy := model.Fact{
		ID: "f_legacy", Kind: "vuln", Title: "历史行",
		DeclaredConfidence: "observed", Proof: "dynamic",
	}
	empty := model.Fact{ID: "f_empty", Kind: "vuln", Title: "未声明"}

	if got := toFactView(explicit); got.ConfidenceState != model.ValueStateDeclared || got.ProofState != model.ValueStateDeclared {
		t.Fatalf("explicit view states = %q/%q", got.ConfidenceState, got.ProofState)
	}
	if got := toFactView(explicit); got.Severity != "critical" || got.SourceRef != "report:r_1#f_1" {
		t.Fatalf("factView lost severity/source_ref: %q/%q", got.Severity, got.SourceRef)
	}
	if got := toFactView(legacy); got.ConfidenceState != model.ValueStateLegacyUnrecorded || got.ProofState != model.ValueStateLegacyUnrecorded {
		t.Fatalf("legacy view states = %q/%q", got.ConfidenceState, got.ProofState)
	}
	if got := toFactView(empty); got.ConfidenceState != model.ValueStateNotRecorded || got.ProofState != model.ValueStateNotRecorded {
		t.Fatalf("empty view states = %q/%q", got.ConfidenceState, got.ProofState)
	}

	raw, err := json.Marshal(factJSONOf(explicit))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["confidence_state"] != model.ValueStateDeclared || obj["proof_state"] != model.ValueStateDeclared {
		t.Fatalf("raw fact JSON states = %v/%v", obj["confidence_state"], obj["proof_state"])
	}
	if obj["severity"] != "critical" || obj["source_ref"] != "report:r_1#f_1" {
		t.Fatalf("raw fact JSON lost severity/source_ref: %v/%v", obj["severity"], obj["source_ref"])
	}
	raw, err = json.Marshal(factJSONOf(legacy))
	if err != nil {
		t.Fatal(err)
	}
	obj = map[string]any{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["confidence_state"] != model.ValueStateLegacyUnrecorded || obj["proof_state"] != model.ValueStateLegacyUnrecorded {
		t.Fatalf("legacy raw JSON states = %v/%v", obj["confidence_state"], obj["proof_state"])
	}

	explicitText := renderFact(explicit)
	for _, forbidden := range []string{"基础值未声明", "历史兼容", "复现方式未记录", "形态未声明"} {
		if strings.Contains(explicitText, forbidden) {
			t.Fatalf("explicit row gained %q:\n%s", forbidden, explicitText)
		}
	}
	legacyText := renderFact(legacy)
	for _, want := range []string{
		"【基础值：observed（历史兼容，未确认显式声明）】",
		"【复现方式：dynamic（历史兼容，未确认显式声明）】",
		"【形态未声明】",
	} {
		if !strings.Contains(legacyText, want) {
			t.Fatalf("legacy row missing %q:\n%s", want, legacyText)
		}
	}
	emptyText := renderFact(empty)
	for _, want := range []string{"【基础值未声明】", "【复现方式未记录】", "【形态未声明】"} {
		if !strings.Contains(emptyText, want) {
			t.Fatalf("undeclared row missing %q:\n%s", want, emptyText)
		}
	}
	// Old inferred is necessarily explicit under the old rules: it keeps the
	// assumption label and must not be marked as undeclared or legacy.
	inferred := model.Fact{ID: "f_inferred", Kind: "vuln", Title: "推断", DeclaredConfidence: "inferred"}
	if got := renderFact(inferred); !strings.Contains(got, "假设（推断）") ||
		strings.Contains(got, "基础值未声明") || strings.Contains(got, "历史兼容") {
		t.Fatalf("old inferred label wrong:\n%s", got)
	}
}

// Withheld rows keep only identity/state: they must not leak the source state
// or the stored value through the participant or operator projection.
func TestWithheldRowsDoNotLeakSourceState(t *testing.T) {
	f := model.Fact{
		ID: "f_hidden", Kind: "vuln",
		DeclaredConfidence: "observed", Proof: "dynamic",
		Severity: "critical", SourceRef: "report:r_1#f_1",
		Withheld: &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"},
	}
	for name, raw := range map[string][]byte{
		"factView": func() []byte { b, _ := json.Marshal(toFactView(f)); return b }(),
		"factJSON": func() []byte { b, _ := json.Marshal(factJSONOf(f)); return b }(),
	} {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, forbidden := range []string{"confidence_state", "proof_state", "declared_confidence", "proof", "severity", "source_ref"} {
			if _, ok := obj[forbidden]; ok {
				t.Fatalf("%s leaked %q for a withheld row: %s", name, forbidden, raw)
			}
		}
	}
}
