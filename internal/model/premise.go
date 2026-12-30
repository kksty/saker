package model

type FactWithheld struct {
	Reason string `json:"reason"`
	Note   string `json:"note,omitempty"`
}

const (
	WithheldAssertionChanged = "assertion_changed"
	WithheldWithdrawn        = "withdrawn"
	WithheldMissing          = "missing"
	WithheldUnknown          = "unknown"
)

func ReviewableKind(kind string) bool {
	switch kind {
	case "host", "service", "vuln", "cred", "loot", "artifact", "source", "access":
		return true
	}
	return false
}

func ReportFindingKind(kind string) bool {
	return kind == "vuln" || kind == "cred"
}

func IndependentReviewKind(kind string) bool {
	return ReportFindingKind(kind)
}

func LatestReviewForClaim(f Fact, reviews []Review) (Review, bool) {
	var latest Review
	found := false
	for _, r := range reviews {
		if r.FactID != f.ID || r.ClaimVersion != f.ClaimVersion || r.ClaimHash != f.ClaimHash || !r.IsJudgment() {
			continue
		}
		if !found || !r.CreatedAt.Before(latest.CreatedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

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

func FactPlaceholder(f Fact) Fact {
	return Fact{
		ID:          f.ID,
		Kind:        f.Kind,
		RetractedAt: f.RetractedAt,
		Withheld:    &FactWithheld{Reason: WithheldUnknown, Note: "本次读取未展示正文"},
	}
}
