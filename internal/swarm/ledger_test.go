package swarm

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The closed-review label is the honesty boundary this mode keeps: disabling
// review relaxes the admission wait, it never turns an unverified assertion
// into a verified one. These are pure display rules and are tested directly.
func TestReviewLabelKeepsUnverifiedUnverified(t *testing.T) {
	cases := []struct {
		name   string
		fact   model.Fact
		off    bool
		expect string
	}{
		{"note is a clue", model.Fact{Kind: "note", Status: "unverified"}, false, "线索（note 不复核）"},
		{"withdrawn beats kind", model.Fact{Kind: "note", Status: "withdrawn"}, false, "已撤回"},
		{"rejected", model.Fact{Kind: "vuln", Status: "rejected"}, true, "已被否定"},
		{"verified", model.Fact{Kind: "vuln", Status: "verified"}, true, "已核验"},
		{"unverified with review open", model.Fact{Kind: "vuln", Status: "unverified"}, false, "未核验"},
		{"unverified with review closed", model.Fact{Kind: "vuln", Status: "unverified"}, true, "未核验（复核关闭）"},
	}
	for _, tc := range cases {
		if got := ReviewLabel(tc.fact, tc.off); got != tc.expect {
			t.Errorf("%s: ReviewLabel = %q, want %q", tc.name, got, tc.expect)
		}
	}
}

func TestEvidenceLabelDistinguishesMissingDigest(t *testing.T) {
	if got := EvidenceLabel(model.Evidence{Digest: "abc"}); got != "已保全（摘要已记录）" {
		t.Fatalf("preserved label = %q", got)
	}
	if got := EvidenceLabel(model.Evidence{}); got != "缺少保全摘要" {
		t.Fatalf("legacy label = %q", got)
	}
	if got := EvidenceStatus(model.Evidence{Digest: "abc"}); got != "preserved" {
		t.Fatalf("preserved status = %q", got)
	}
	if got := EvidenceStatus(model.Evidence{}); got != "missing_digest" {
		t.Fatalf("missing digest status = %q", got)
	}
}
