package model

// Read-side helpers around a fact's independent reviews. ReviewableKind says
// which kinds an independent read-only proof can establish; LatestReviewForClaim
// and CurrentProof resolve the record bound to a fact's current assertion;
// FactPlaceholder is the session-visible identity of an assertion whose content
// is withheld.

// ReviewableKind describes assertions an independent read-only proof can
// establish. Notes remain reference material; preserving bytes never verifies
// a host, service, credential or business claim by itself.
func ReviewableKind(kind string) bool {
	switch kind {
	case "host", "service", "vuln", "cred", "loot", "artifact":
		return true
	}
	return false
}

// LatestReviewForClaim returns the newest judgment record bound to the fact's
// current assertion. A record for an older claim version is history, not a
// review of the current content. An attempt record (a review run that produced
// no readable verdict, ReviewKindAttempt) is skipped: it says nothing about the
// assertion, and letting it win would hide an earlier judgment that does.
//
// The slice order is deliberately not part of the contract: store.Reviews
// returns newest-first, the persisted ledger keeps append order, and both are
// valid inputs. "Newest" is decided by CreatedAt, with a same-instant tie going
// to the later slice element (the later append).
func LatestReviewForClaim(f Fact, reviews []Review) (Review, bool) {
	var latest Review
	found := false
	for _, r := range reviews {
		if r.FactID != f.ID || r.ClaimVersion != f.ClaimVersion || r.ClaimHash != f.ClaimHash || !r.IsJudgment() {
			continue
		}
		// !Before covers the equal case, so a same-instant later element wins.
		if !found || !r.CreatedAt.Before(latest.CreatedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

// LatestAttemptForClaim returns the newest attempt record bound to the fact's
// current assertion, i.e. a review that ran but did not deliver a judgment.
// Callers use it to explain a missing judgment ("the last attempt did not hand
// in a verdict") without presenting that attempt as one.
func LatestAttemptForClaim(f Fact, reviews []Review) (Review, bool) {
	var latest Review
	found := false
	for _, r := range reviews {
		if r.FactID != f.ID || r.ClaimVersion != f.ClaimVersion || r.ClaimHash != f.ClaimHash || r.IsJudgment() {
			continue
		}
		if !found || !r.CreatedAt.Before(latest.CreatedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

// CurrentProof returns the newest passing judgment of the fact's current
// assertion. Reviews are records, not ledger state, so the fact itself is never
// required to carry a verdict: a pass from an independent read-only run is
// proof of the assertion it was bound to, and nothing more. An attempt record
// is never a proof: its verdict is a placeholder, not a conclusion.
func CurrentProof(f Fact, reviews []Review) (Review, bool) {
	var latest Review
	found := false
	for _, r := range reviews {
		if r.FactID != f.ID || r.ClaimVersion != f.ClaimVersion || r.ClaimHash != f.ClaimHash ||
			r.Verdict != "pass" || r.VerifierRun == "" || !r.IsJudgment() {
			continue
		}
		if !found || !r.CreatedAt.Before(latest.CreatedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

// FactPlaceholder is the session-visible identity of an assertion whose content
// is withheld. The withdrawal fields are kept so a reader can tell a withheld
// row from an active one.
func FactPlaceholder(f Fact) Fact {
	return Fact{ID: f.ID, Kind: f.Kind, RetractedAt: f.RetractedAt}
}
