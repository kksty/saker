package model

import (
	"testing"
	"time"
)

// Review slices reach this helper in two different orders: the persisted ledger
// keeps append order, store.Reviews returns newest-first. "Newest verdict for the
// current assertion" must be decided by the verdict's time, never by slice
// position, or readiness and the automatic queue disagree about the same fact.
func TestLatestReviewForClaimIsOrderIndependent(t *testing.T) {
	f := Fact{ID: "f_1", ClaimVersion: 3, ClaimHash: "hash-3"}
	older := Review{ID: "rv_old", FactID: "f_1", ClaimVersion: 3, ClaimHash: "hash-3", Verdict: "pass", CreatedAt: time.Unix(100, 0)}
	newer := Review{ID: "rv_new", FactID: "f_1", ClaimVersion: 3, ClaimHash: "hash-3", Verdict: "needs_evidence", CreatedAt: time.Unix(200, 0)}

	cases := map[string][]Review{
		"append order": {older, newer},
		"newest first": {newer, older},
	}
	for name, reviews := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := LatestReviewForClaim(f, reviews)
			if !ok || got.ID != "rv_new" {
				t.Fatalf("latest review = %+v (ok=%v), want rv_new", got, ok)
			}
		})
	}
}

// Two verdicts written in the same instant cannot be ordered by time; the later
// append (later slice element) is the one that actually overwrote the state.
func TestLatestReviewForClaimTieTakesLaterElement(t *testing.T) {
	at := time.Unix(100, 0)
	f := Fact{ID: "f_2", ClaimVersion: 1, ClaimHash: "hash-1"}
	first := Review{ID: "rv_1", FactID: "f_2", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", CreatedAt: at}
	second := Review{ID: "rv_2", FactID: "f_2", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "needs_evidence", CreatedAt: at}

	got, ok := LatestReviewForClaim(f, []Review{first, second})
	if !ok || got.ID != "rv_2" {
		t.Fatalf("same-instant verdict = %+v (ok=%v), want the later element rv_2", got, ok)
	}
}

// A verdict for an older assertion is history: changing the claim must not let
// the old proof speak for the new content.
func TestLatestReviewForClaimIgnoresOlderAssertions(t *testing.T) {
	f := Fact{ID: "f_3", ClaimVersion: 2, ClaimHash: "hash-2"}
	stale := Review{ID: "rv_stale", FactID: "f_3", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", CreatedAt: time.Unix(300, 0)}
	current := Review{ID: "rv_current", FactID: "f_3", ClaimVersion: 2, ClaimHash: "hash-2", Verdict: "needs_evidence", CreatedAt: time.Unix(100, 0)}

	got, ok := LatestReviewForClaim(f, []Review{stale, current})
	if !ok || got.ID != "rv_current" {
		t.Fatalf("latest review = %+v (ok=%v), want the current assertion's rv_current", got, ok)
	}
}

// Reviews are records, not ledger state: the fact itself carries no verdict, so
// proof is "the newest passing record bound to the assertion that is current
// now". A needs_evidence record written first does not erase the proof a later
// pass provides; both records coexist.
func TestCurrentProofTakesNewestPassOnCurrentAssertion(t *testing.T) {
	f := Fact{ID: "f_4", ClaimVersion: 1, ClaimHash: "hash-1"}
	needs := Review{ID: "rv_needs", FactID: "f_4", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "needs_evidence", CreatedAt: time.Unix(100, 0)}
	first := Review{ID: "rv_pass_1", FactID: "f_4", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", VerifierRun: "run-1", CreatedAt: time.Unix(200, 0)}
	second := Review{ID: "rv_pass_2", FactID: "f_4", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", VerifierRun: "run-2", CreatedAt: time.Unix(300, 0)}

	for name, reviews := range map[string][]Review{
		"append order": {needs, first, second},
		"newest first": {second, first, needs},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := CurrentProof(f, reviews)
			if !ok || got.ID != "rv_pass_2" {
				t.Fatalf("current proof = %+v (ok=%v), want the newest pass rv_pass_2", got, ok)
			}
		})
	}

	// A pass with no verifier run is not reproducible proof: it records a claim,
	// not a rerun, so it is not a receipt.
	unreproducible := Review{ID: "rv_bare", FactID: "f_4", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", CreatedAt: time.Unix(400, 0)}
	if got, ok := CurrentProof(f, []Review{needs, unreproducible}); ok {
		t.Fatalf("bare pass counted as proof: %+v", got)
	}

	// The same records stop proving once the assertion changes: v1 records are
	// history for v2.
	moved := f
	moved.ClaimVersion, moved.ClaimHash = 2, "hash-2"
	if got, ok := CurrentProof(moved, []Review{needs, first, second}); ok {
		t.Fatalf("a v1 pass proved the v2 assertion: %+v", got)
	}
}

// A review attempt that produced no verdict is not a judgment: it must not win
// as "the latest review" or count as proof, while the earlier judgment stays
// readable and the attempt itself is available by its own query.
func TestAttemptRecordsAreNotJudgments(t *testing.T) {
	f := Fact{ID: "f_7", ClaimVersion: 1, ClaimHash: "hash-1"}
	pass := Review{
		ID: "rv_pass", FactID: "f_7", ClaimVersion: 1, ClaimHash: "hash-1",
		Verdict: "pass", Notes: "重跑一致", VerifierRun: "run-1", CreatedAt: time.Unix(100, 0),
	}
	attempt := Review{
		ID: "rv_attempt", FactID: "f_7", ClaimVersion: 1, ClaimHash: "hash-1",
		Kind: ReviewKindAttempt, Verdict: "needs_evidence",
		Diagnostic: "复核运行没有给出可用判定：没写 review.json",
		VerifierRun: "run-2", CreatedAt: time.Unix(200, 0),
	}
	if attempt.IsJudgment() {
		t.Fatal("an attempt read as a judgment")
	}
	if got, ok := LatestReviewForClaim(f, []Review{pass, attempt}); !ok || got.ID != "rv_pass" {
		t.Fatalf("latest review = %+v (ok=%v), want the earlier judgment", got, ok)
	}
	if got, ok := CurrentProof(f, []Review{attempt, pass}); !ok || got.ID != "rv_pass" {
		t.Fatalf("current proof = %+v (ok=%v), want the reasoned pass", got, ok)
	}
	if got, ok := LatestAttemptForClaim(f, []Review{pass, attempt}); !ok || got.ID != "rv_attempt" {
		t.Fatalf("latest attempt = %+v (ok=%v), want rv_attempt", got, ok)
	}
	// A pass with no notes is still a judgment: the gap is the missing basis,
	// not a nonexistent verdict.
	bare := Review{ID: "rv_bare", FactID: "f_7", ClaimVersion: 1, ClaimHash: "hash-1", Verdict: "pass", CreatedAt: time.Unix(300, 0)}
	if !bare.IsJudgment() {
		t.Fatal("a historical row with no kind read as an attempt")
	}
	if got, ok := LatestReviewForClaim(f, []Review{bare}); !ok || got.ID != "rv_bare" {
		t.Fatalf("basis-less pass = %+v (ok=%v), want it recorded as the judgment", got, ok)
	}
}

// FactPlaceholder keeps only the identity of a withheld assertion: a session
// reader must be able to see that the row exists and was withdrawn, but not the
// text the frozen read no longer covers.
func TestFactPlaceholderKeepsIdentityAndWithdrawalOnly(t *testing.T) {
	at := time.Unix(500, 0)
	f := Fact{
		ID: "f_5", IntentID: "in_1", Kind: "vuln", Title: "内部标题", Summary: "敏感正文",
		ClaimVersion: 3, ClaimHash: "hash-3", EvidenceIDs: []string{"e_1"},
		RetractedAt: &at, RetractedBy: "pt_operator", RetractionReason: "不应保留",
	}
	got := FactPlaceholder(f)
	if got.ID != f.ID || got.Kind != f.Kind || got.RetractedAt == nil || !got.RetractedAt.Equal(at) {
		t.Fatalf("placeholder lost identity/withdrawal: %+v", got)
	}
	if got.Summary != "" || got.Title != "" || got.ClaimVersion != 0 || got.ClaimHash != "" || len(got.EvidenceIDs) != 0 || got.IntentID != "" {
		t.Fatalf("placeholder leaked withheld content: %+v", got)
	}
	if !got.Withdrawn() || !got.Unusable() {
		t.Fatalf("placeholder does not read as withdrawn: %+v", got)
	}
}

// Withdrawal is the fact's only state: it is carried by RetractedAt, and a row
// without one is active regardless of how it was produced.
func TestFactStateIsWithdrawalOnly(t *testing.T) {
	at := time.Unix(600, 0)
	active := Fact{ID: "f_6", Kind: "vuln", DeclaredConfidence: "inferred"}
	if active.Withdrawn() || active.Unusable() {
		t.Fatalf("an active row read as withdrawn: %+v", active)
	}
	withdrawn := active
	withdrawn.RetractedAt = &at
	if !withdrawn.Withdrawn() || !withdrawn.Unusable() {
		t.Fatalf("a retracted row did not read as withdrawn: %+v", withdrawn)
	}
	// The declared base is the writer's claim, independent of withdrawal.
	if !active.Assumption() {
		t.Fatal("inferred base was not read as an assumption")
	}
	observed := active
	observed.DeclaredConfidence = "observed"
	if observed.Assumption() {
		t.Fatal("observed base was read as an assumption")
	}
}
