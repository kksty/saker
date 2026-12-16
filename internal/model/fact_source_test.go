package model

import (
	"encoding/json"
	"testing"
)

// A stored value and its optional source marker derive three read-time classes:
// empty is not_recorded; an explicit source (or an old value the old rules
// could only store when explicitly declared) is declared; any other non-empty
// legacy value is legacy_unrecorded. The test pins both fields because the
// reader must never read a legacy compatibility default as a declaration.
func TestConfidenceAndProofSourceStates(t *testing.T) {
	confidence := []struct {
		name string
		fact Fact
		want string
	}{
		{"omitted", Fact{}, ValueStateNotRecorded},
		{"explicit observed", Fact{DeclaredConfidence: "observed", ConfidenceSource: ValueSourceDeclared}, ValueStateDeclared},
		{"legacy observed default", Fact{DeclaredConfidence: "observed"}, ValueStateLegacyUnrecorded},
		{"old inferred is necessarily explicit", Fact{DeclaredConfidence: "inferred"}, ValueStateDeclared},
		{"new inferred declared", Fact{DeclaredConfidence: "inferred", ConfidenceSource: ValueSourceDeclared}, ValueStateDeclared},
		{"empty value wins over stray source", Fact{ConfidenceSource: ValueSourceDeclared}, ValueStateNotRecorded},
	}
	for _, tc := range confidence {
		if got := tc.fact.ConfidenceState(); got != tc.want {
			t.Fatalf("%s: confidence state = %q, want %q", tc.name, got, tc.want)
		}
	}

	proof := []struct {
		name string
		fact Fact
		want string
	}{
		{"omitted", Fact{}, ValueStateNotRecorded},
		{"explicit static", Fact{Proof: "static", ProofSource: ValueSourceDeclared}, ValueStateDeclared},
		{"explicit dynamic", Fact{Proof: "dynamic", ProofSource: ValueSourceDeclared}, ValueStateDeclared},
		{"legacy dynamic default", Fact{Proof: "dynamic"}, ValueStateLegacyUnrecorded},
		{"old static is necessarily explicit", Fact{Proof: "static"}, ValueStateDeclared},
		{"empty value wins over stray source", Fact{ProofSource: ValueSourceDeclared}, ValueStateNotRecorded},
	}
	for _, tc := range proof {
		if got := tc.fact.ProofState(); got != tc.want {
			t.Fatalf("%s: proof state = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Reader-facing labels mark only the ambiguous states: an undeclared value and
// a legacy value whose provenance cannot be confirmed. Explicit values keep
// their previous rendering (inferred already carries AssumptionLabel).
func TestSourceStateLabels(t *testing.T) {
	declared := Fact{DeclaredConfidence: "observed", ConfidenceSource: ValueSourceDeclared, Proof: "static", ProofSource: ValueSourceDeclared}
	if got := declared.ConfidenceStateLabel(); got != "" {
		t.Fatalf("explicit observed gained a label: %q", got)
	}
	if got := declared.ProofStateLabel(); got != "" {
		t.Fatalf("explicit static gained a label: %q", got)
	}
	legacy := Fact{DeclaredConfidence: "observed", Proof: "dynamic"}
	if got := legacy.ConfidenceStateLabel(); got == "" || got == "observed" {
		t.Fatalf("legacy observed label = %q, want an explicit legacy note", got)
	}
	if got := legacy.ProofStateLabel(); got == "" || got == "dynamic" {
		t.Fatalf("legacy dynamic label = %q, want an explicit legacy note", got)
	}
	empty := Fact{}
	if got := empty.ConfidenceStateLabel(); got != "基础值未声明" {
		t.Fatalf("empty confidence label = %q", got)
	}
	if got := empty.ProofStateLabel(); got != "复现方式未记录" {
		t.Fatalf("empty proof label = %q", got)
	}
	inferred := Fact{DeclaredConfidence: "inferred"}
	if !inferred.Assumption() || inferred.ConfidenceState() != ValueStateDeclared {
		t.Fatalf("old inferred must stay an explicit declared assumption: state=%q", inferred.ConfidenceState())
	}
}

// Old JSON without the source fields decodes as legacy/unrecorded; new JSON
// carrying confidence_source/proof_source decodes as declared. No required
// field was added, so an old consumer can still decode the same object.
func TestSourceStateFromLegacyAndNewJSON(t *testing.T) {
	var old Fact
	if err := json.Unmarshal([]byte(`{"id":"f_old","kind":"vuln","declared_confidence":"observed","proof":"dynamic"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.ConfidenceState() != ValueStateLegacyUnrecorded || old.ProofState() != ValueStateLegacyUnrecorded {
		t.Fatalf("old JSON states = %q/%q", old.ConfidenceState(), old.ProofState())
	}
	var oldInferred Fact
	if err := json.Unmarshal([]byte(`{"id":"f_inf","declared_confidence":"inferred"}`), &oldInferred); err != nil {
		t.Fatal(err)
	}
	if oldInferred.ConfidenceState() != ValueStateDeclared {
		t.Fatalf("old inferred state = %q, want declared", oldInferred.ConfidenceState())
	}
	var explicit Fact
	if err := json.Unmarshal([]byte(`{"id":"f_new","declared_confidence":"observed","confidence_source":"declared","proof":"static","proof_source":"declared"}`), &explicit); err != nil {
		t.Fatal(err)
	}
	if explicit.ConfidenceState() != ValueStateDeclared || explicit.ProofState() != ValueStateDeclared {
		t.Fatalf("new JSON states = %q/%q", explicit.ConfidenceState(), explicit.ProofState())
	}
	var empty Fact
	if err := json.Unmarshal([]byte(`{"id":"f_empty"}`), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.ConfidenceState() != ValueStateNotRecorded || empty.ProofState() != ValueStateNotRecorded {
		t.Fatalf("empty JSON states = %q/%q", empty.ConfidenceState(), empty.ProofState())
	}
}
