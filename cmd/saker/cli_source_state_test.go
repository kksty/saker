package main

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The model-visible CLI fact read must show the derived provenance state next
// to the raw values: explicit declarations, legacy compatibility values (old
// observed/dynamic without a source) and undeclared values are distinguishable.
// A missing proof is never rendered as dynamic; an undeclared claim form stays
// empty rather than reading as observation.
func TestCLIFactSourceStates(t *testing.T) {
	cases := []struct {
		name          string
		fact          model.Fact
		wantConfState string
		wantProofVal  string
		wantProofSt   string
		wantClaimForm string
	}{
		{
			name: "explicit declaration",
			fact: model.Fact{
				ID: "f_state", Kind: "vuln", IntentID: "in_1", Title: "显式",
				Summary:            "短摘要",
				DeclaredConfidence: "observed", ConfidenceSource: model.ValueSourceDeclared,
				Proof: "static", ProofSource: model.ValueSourceDeclared,
				ClaimForm: model.ClaimFormObservation,
			},
			wantConfState: "declared", wantProofVal: "static", wantProofSt: "declared", wantClaimForm: "observation",
		},
		{
			name: "legacy compatibility values",
			fact: model.Fact{
				ID: "f_state", Kind: "vuln", IntentID: "in_1", Title: "历史",
				Summary:            "短摘要",
				DeclaredConfidence: "observed", Proof: "dynamic",
			},
			wantConfState: "legacy_unrecorded", wantProofVal: "dynamic", wantProofSt: "legacy_unrecorded", wantClaimForm: "",
		},
		{
			name: "undeclared values",
			fact: model.Fact{
				ID: "f_state", Kind: "vuln", IntentID: "in_1", Title: "未声明",
				Summary: "短摘要",
			},
			wantConfState: "not_recorded", wantProofVal: "", wantProofSt: "not_recorded", wantClaimForm: "",
		},
	}
	for _, tc := range cases {
		_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_state"): cliDetailFixture(t, tc.fact)})
		out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_state")
		if code != 0 {
			t.Fatalf("%s: exit = %d, stderr = %s", tc.name, code, errOut)
		}
		head := cliFindLine(t, out, "type=fact\tid=f_state")
		for key, want := range map[string]string{
			"declared_confidence": tc.fact.DeclaredConfidence,
			"confidence_state":    tc.wantConfState,
			"proof":               tc.wantProofVal,
			"proof_state":         tc.wantProofSt,
		} {
			if got := cliFieldValue(head, key); got != want {
				t.Fatalf("%s: head %s = %q, want %q: %q", tc.name, key, got, want, head)
			}
		}
		meta := cliFindLine(t, out, "type=fact_meta")
		if got := cliFieldValue(meta, "claim_form"); got != tc.wantClaimForm {
			t.Fatalf("%s: claim_form = %q, want %q: %q", tc.name, got, tc.wantClaimForm, meta)
		}
	}
}
