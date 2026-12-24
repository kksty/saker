package main

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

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

func TestCLIFactsListPrefersWireDerivedState(t *testing.T) {
	page := `{"facts":[` +
		`{"id":"f_explicit","kind":"vuln","intent_id":"in_1","title":"显式声明","summary":"显式 observed/dynamic","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence":0,"claim_version":1},` +
		`{"id":"f_legacy","kind":"vuln","intent_id":"in_1","title":"旧 wire","summary":"旧的 observed/dynamic","declared_confidence":"observed","origin":"declared","proof":"dynamic","claim_version":1},` +
		`{"id":"f_withdrawn","kind":"vuln","withdrawn":true,"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"}}` +
		`],"has_more":false,"next_cursor":"","snapshot_version":{"epoch":"ep","seq":5},"total":3}`
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts"): page})
	out, errOut, code := runCLITest(t, srv, "facts", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)

	explicit := cliFindLine(t, out, "type=fact\tid=f_explicit")
	for key, want := range map[string]string{
		"withdrawn":           "false",
		"declared_confidence": "observed",
		"confidence_state":    "declared",
		"proof":               "dynamic",
		"proof_state":         "declared",
	} {
		if got := cliFieldValue(explicit, key); got != want {
			t.Fatalf("explicit wire row %s = %q, want %q: %q", key, got, want, explicit)
		}
	}

	legacy := cliFindLine(t, out, "type=fact\tid=f_legacy")
	for key, want := range map[string]string{
		"confidence_state": "legacy_unrecorded",
		"proof_state":      "legacy_unrecorded",
	} {
		if got := cliFieldValue(legacy, key); got != want {
			t.Fatalf("old wire row %s = %q, want model-derived %q: %q", key, got, want, legacy)
		}
	}

	withdrawn := cliFindLine(t, out, "type=fact\tid=f_withdrawn")
	for _, want := range []string{
		"withdrawn=true",
		"withheld=true",
		"withheld_reason=withdrawn",
		"withheld_note=本次读取未展示正文：该记录已撤回",
	} {
		if !strings.Contains(withdrawn, want) {
			t.Fatalf("withdrawn withheld row missing %q: %q", want, withdrawn)
		}
	}
	if got := cliFieldValue(withdrawn, "withdrawn_at"); got != "" {
		t.Fatalf("withdrawn_at = %q, want empty (never synthesized): %q", got, withdrawn)
	}
	for _, absent := range []string{"claim_version", "title", "summary", "evidence", "refs_count", "refs", "refs_truncated", "pending_evidence"} {
		if cliHasField(withdrawn, absent) {
			t.Fatalf("withdrawn withheld row leaked %s: %q", absent, withdrawn)
		}
	}
}

func TestCLIFactsListAndDetailAgreeOnWireDerivedState(t *testing.T) {
	list := `{"facts":[` +
		`{"id":"f_ck2taq3","kind":"vuln","intent_id":"in_mw753h3","title":"部分缺失的结论","summary":"两份声明，其中一份不可读","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence_ids":["e_3pu4x25"],"evidence":1,"refs":[{"scheme":"file","locator":"raw/missing.txt"}],"claim_version":1},` +
		`{"id":"f_qa7nijm","kind":"vuln","withdrawn":true,"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"}}` +
		`],"has_more":false,"next_cursor":"","snapshot_version":{"epoch":"ep","seq":1},"total":2}`
	detailExplicit := `{"fact":{"id":"f_ck2taq3","kind":"vuln","intent_id":"in_mw753h3","title":"部分缺失的结论","summary":"两份声明，其中一份不可读","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":1,"evidence_ids":["e_3pu4x25"],"refs":[{"scheme":"file","locator":"raw/missing.txt"}],"withdrawn":false,"claim_version":1},"evidence":[{"id":"e_3pu4x25","name":"ok.txt","size":16,"uri":".evidence/objects/x","digest":"x"}],"version":1}`
	detailWithdrawn := `{"fact":{"id":"f_qa7nijm","kind":"vuln","retracted_at":"2026-12-16T07:41:34.3697187+08:00","withdrawn":true,"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"}},"evidence":[],"version":2,"claim_version":1,"current_claim_version":1,"current_record_version":2,"record_version":2,"historical":false,"selection":"current"}`
	detailBitOnly := `{"fact":{"id":"f_only_bit","kind":"vuln","withdrawn":true,"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"}},"evidence":[],"version":1}`
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts"):            list,
		cliTestPath("/facts/f_ck2taq3"):  detailExplicit,
		cliTestPath("/facts/f_qa7nijm"):  detailWithdrawn,
		cliTestPath("/facts/f_only_bit"): detailBitOnly,
	})

	out, errOut, code := runCLITest(t, srv, "facts", "--limit", "10")
	if code != 0 {
		t.Fatalf("list exit = %d, stderr = %s", code, errOut)
	}
	listExplicit := cliFindLine(t, out, "type=fact\tid=f_ck2taq3")
	listWithdrawn := cliFindLine(t, out, "type=fact\tid=f_qa7nijm")

	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_ck2taq3")
	if code != 0 {
		t.Fatalf("detail exit = %d, stderr = %s", code, errOut)
	}
	detailHead := cliFindLine(t, out, "type=fact\tid=f_ck2taq3")
	for _, key := range []string{"withdrawn", "confidence_state", "proof_state"} {
		if l, d := cliFieldValue(listExplicit, key), cliFieldValue(detailHead, key); l != d {
			t.Fatalf("list/detail disagree on %s: list=%q detail=%q\nlist: %q\ndetail: %q", key, l, d, listExplicit, detailHead)
		}
	}
	if got := cliFieldValue(detailHead, "confidence_state"); got != "declared" {
		t.Fatalf("detail confidence_state = %q, want declared: %q", got, detailHead)
	}

	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_qa7nijm")
	if code != 0 {
		t.Fatalf("withdrawn detail exit = %d, stderr = %s", code, errOut)
	}
	detailWithdrawnHead := cliFindLine(t, out, "type=fact\tid=f_qa7nijm")
	if cliFieldValue(listWithdrawn, "withdrawn") != "true" || cliFieldValue(detailWithdrawnHead, "withdrawn") != "true" {
		t.Fatalf("withdrawn row should be withdrawn=true in both reads: list=%q detail=%q", listWithdrawn, detailWithdrawnHead)
	}
	if got := cliFieldValue(listWithdrawn, "withdrawn_at"); got != "" {
		t.Fatalf("list withdrawn_at = %q, want empty: %q", got, listWithdrawn)
	}
	if got := cliFieldValue(detailWithdrawnHead, "withdrawn_at"); got != "2026-12-16T07:41:34+08:00" {
		t.Fatalf("detail withdrawn_at = %q, want the real retracted_at: %q", got, detailWithdrawnHead)
	}
	for _, row := range []string{listWithdrawn, detailWithdrawnHead} {
		for _, absent := range []string{"refs_count", "refs", "refs_truncated", "claim_version", "title", "summary", "evidence"} {
			if cliHasField(row, absent) {
				t.Fatalf("withdrawn withheld row leaked %s: %q", absent, row)
			}
		}
	}

	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_only_bit")
	if code != 0 {
		t.Fatalf("bit-only detail exit = %d, stderr = %s", code, errOut)
	}
	bitOnly := cliFindLine(t, out, "type=fact\tid=f_only_bit")
	if cliFieldValue(bitOnly, "withdrawn") != "true" {
		t.Fatalf("bit-only withheld detail lost withdrawn=true: %q", bitOnly)
	}
	if got := cliFieldValue(bitOnly, "withdrawn_at"); got != "" {
		t.Fatalf("bit-only withheld detail synthesized withdrawn_at=%q: %q", got, bitOnly)
	}
}
