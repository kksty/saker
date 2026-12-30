package material

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

func evidenceFixture(ids ...string) map[string]model.Evidence {
	out := make(map[string]model.Evidence, len(ids))
	for _, id := range ids {
		out[id] = model.Evidence{ID: id, URI: "in_1/" + id + ".txt", Digest: strings.Repeat("a", 64)}
	}
	return out
}

func TestSourceAndArtifactSupportAcceptanceButNeverEnterIndependentReview(t *testing.T) {
	byEvidence := evidenceFixture("e_src")
	for _, kind := range []string{"source", "artifact"} {
		f := model.Fact{ID: "f_" + kind, Kind: kind, Title: "同一源码原件", EvidenceIDs: []string{"e_src"}}
		a := AssessFact(f, byEvidence, nil)
		if !a.Acceptance.Allowed || a.Acceptance.Code != CodeRegistered {
			t.Fatalf("%s acceptance = %+v, want usable registered material", kind, a.Acceptance)
		}
		if a.Review.Allowed || a.Review.State != StateNotReviewEligible || a.Review.Code != CodeReviewNotEligible {
			t.Fatalf("%s review = %+v, want not-review-eligible", kind, a.Review)
		}
		if a.Review.Reason == "" || !strings.Contains(a.Review.Reason, "不会因此自动进入独立复核队列") {
			t.Fatalf("%s review reason = %q, want an explicit queue exclusion", kind, a.Review.Reason)
		}
		if !a.Report.Allowed || a.Report.Code != CodeScopeMaterial || a.FindingEligible() || !a.ScopeMaterialEligible() {
			t.Fatalf("%s report = %+v, want scope material rather than a finding", kind, a.Report)
		}
	}
	vuln := AssessFact(model.Fact{ID: "f_vuln", Kind: "vuln", EvidenceIDs: []string{"e_src"}}, byEvidence, nil)
	if !vuln.Review.Allowed || vuln.Review.Code != CodeReviewEligible || !vuln.FindingEligible() {
		t.Fatalf("vuln review/report = %+v / %+v, want review-eligible finding", vuln.Review, vuln.Report)
	}
}

func TestClueWithOriginalAndAlteredOriginalUseDistinctReasons(t *testing.T) {
	byEvidence := evidenceFixture("e_ok")
	clue := AssessFact(model.Fact{ID: "f_clue", Kind: "note", Title: "线索有原件", EvidenceIDs: []string{"e_ok"}}, byEvidence, nil)
	if clue.Acceptance.Allowed || clue.Acceptance.State != StateClueOnly || clue.Acceptance.Code != CodeClueOnly {
		t.Fatalf("clue acceptance = %+v, want clue_only", clue.Acceptance)
	}
	if !strings.Contains(clue.Acceptance.Reason, "线索") {
		t.Fatalf("clue acceptance reason = %q", clue.Acceptance.Reason)
	}
	if clue.Coverage.Code != CodeClueOnly || clue.Report.Code != CodeClueMaterial || clue.FindingEligible() || clue.BasisEligible() {
		t.Fatalf("clue coverage/report = %+v / %+v, want clue-only non-finding", clue.Coverage, clue.Report)
	}

	altered := model.Fact{ID: "f_vuln", Kind: "vuln", Title: "原件被改", EvidenceIDs: []string{"e_ok"}}
	mismatch := func(model.Evidence) error {
		return fmt.Errorf("%w：证据 e_ok 登记 aaaa，实际 bbbb", evidence.ErrDigestMismatch)
	}
	bad := AssessFact(altered, byEvidence, mismatch)
	for name, d := range map[string]Decision{
		"acceptance": bad.Acceptance, "coverage": bad.Coverage, "report": bad.Report,
	} {
		if d.Allowed || d.State != StateEvidenceAltered || d.Code != CodeEvidenceIntegrity {
			t.Fatalf("altered %s = %+v, want evidence_integrity", name, d)
		}
		if d.Reason == clue.Acceptance.Reason || !strings.Contains(d.Reason, "原件校验失败") {
			t.Fatalf("altered %s reason = %q, want the integrity failure wording", name, d.Reason)
		}
	}
	if bad.FindingEligible() || bad.BasisEligible() {
		t.Fatalf("altered original was still reportable: %+v", bad.Report)
	}

	clueAltered := AssessFact(model.Fact{ID: "f_clue_bad", Kind: "note", EvidenceIDs: []string{"e_ok"}}, byEvidence, mismatch)
	if clueAltered.Acceptance.Code != CodeEvidenceIntegrity {
		t.Fatalf("clue with altered original acceptance = %+v, want integrity before clue-only", clueAltered.Acceptance)
	}
}

func TestAlteredOriginalFailsAcceptanceWhileLedgerViewDoesNotRecheckBytes(t *testing.T) {
	byEvidence := evidenceFixture("e_ok")
	f := model.Fact{ID: "f_1", Kind: "vuln", EvidenceIDs: []string{"e_ok"}}
	ledgerView := AssessFact(f, byEvidence, nil)
	if !ledgerView.Acceptance.Allowed || !ledgerView.Coverage.Allowed {
		t.Fatalf("ledger view = %+v, want registered digest accepted without recomputing bytes", ledgerView)
	}
	dbView := AssessFact(f, byEvidence, func(model.Evidence) error {
		return fmt.Errorf("%w：登记 aaaa，实际 bbbb", evidence.ErrDigestMismatch)
	})
	if dbView.Acceptance.Allowed || dbView.Coverage.Allowed || dbView.Report.Allowed {
		t.Fatalf("byte-verifying view = %+v, want integrity failure", dbView)
	}
}

func TestCoverageTreatsExtraRefsAsPartialButReportKeepsFinding(t *testing.T) {
	byEvidence := evidenceFixture("e_ok")
	refs := []model.Ref{{Scheme: model.RefURL, Locator: "https://target.example/admin"}}
	vuln := AssessFact(model.Fact{
		ID: "f_vuln", Kind: "vuln", EvidenceIDs: []string{"e_ok"}, Refs: refs,
	}, byEvidence, nil)
	if vuln.Acceptance.Allowed != true || vuln.Report.Allowed != true || vuln.Report.Code != CodeFinding || !vuln.FindingEligible() {
		t.Fatalf("evidence+refs acceptance/report = %+v / %+v, want accepted finding", vuln.Acceptance, vuln.Report)
	}
	if vuln.Coverage.Allowed || vuln.Coverage.State != StateReferencesAlso || vuln.Coverage.Code != CodeReferencesAlso {
		t.Fatalf("evidence+refs coverage = %+v, want references_also partial material", vuln.Coverage)
	}
	if !strings.Contains(vuln.Coverage.Reason, "另有引用没有可核对的原件") {
		t.Fatalf("evidence+refs coverage reason = %q", vuln.Coverage.Reason)
	}
	if len(vuln.Gaps) == 0 || !strings.Contains(strings.Join(vuln.Gaps, "；"), "另有引用没有可核对的原件") {
		t.Fatalf("evidence+refs gaps = %v, want the unregistered refs disclosed", vuln.Gaps)
	}

	refsOnly := AssessFact(model.Fact{ID: "f_refs", Kind: "vuln", Refs: refs}, byEvidence, nil)
	if refsOnly.Coverage.Allowed || refsOnly.Coverage.Code != CodeReferencesOnly || refsOnly.Acceptance.Allowed {
		t.Fatalf("refs-only coverage/acceptance = %+v / %+v, want partial and not acceptable", refsOnly.Coverage, refsOnly.Acceptance)
	}
	clueWithRefs := AssessFact(model.Fact{ID: "f_clue", Kind: "note", EvidenceIDs: []string{"e_ok"}, Refs: refs}, byEvidence, nil)
	if clueWithRefs.Coverage.Code != CodeClueOnly || clueWithRefs.Report.Code != CodeClueMaterial {
		t.Fatalf("clue+refs coverage/report = %+v / %+v, want clue to stay primary", clueWithRefs.Coverage, clueWithRefs.Report)
	}
}

func TestMissingAndUnreadableOriginalsAreNotUsableAcceptance(t *testing.T) {
	byEvidence := evidenceFixture("e_ok")
	f := model.Fact{ID: "f_1", Kind: "artifact", EvidenceIDs: []string{"e_ok"}}
	missing := AssessFact(f, byEvidence, func(model.Evidence) error { return evidence.ErrMissing })
	if missing.Acceptance.Allowed || missing.Acceptance.Code != CodeEvidenceMissing || missing.Acceptance.State != StateEvidenceMissing {
		t.Fatalf("missing original acceptance = %+v", missing.Acceptance)
	}
	unreadable := AssessFact(f, byEvidence, func(model.Evidence) error { return fmt.Errorf("permission denied") })
	if unreadable.Acceptance.Allowed || unreadable.Acceptance.Code != CodeEvidenceIntegrity || unreadable.Acceptance.State != StateEvidenceUnreadable {
		t.Fatalf("unreadable original acceptance = %+v", unreadable.Acceptance)
	}

	withdrawn := model.Fact{ID: "f_w", Kind: "vuln", EvidenceIDs: []string{"e_ok"}, RetractedAt: &f.CreatedAt}
	a := AssessFact(withdrawn, byEvidence, nil)
	if a.Acceptance.Allowed || a.Acceptance.Code != CodeWithdrawn || a.Review.Allowed || a.Report.Allowed {
		t.Fatalf("withdrawn material = %+v / %+v / %+v, want all uses blocked", a.Acceptance, a.Review, a.Report)
	}
}
