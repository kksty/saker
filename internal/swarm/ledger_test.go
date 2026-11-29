package swarm

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A pinned fact or a basis-only fact already appeared in Sources, but its
// evidence did not resolve in the detail projection.
func TestLedgerResolvesEvidenceForEveryFactSource(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var facts []model.Fact
	owner, err := st.CreateIntent(model.Intent{Title: "记录来源"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pinned.txt", "basis.txt"} {
		evidence, err := st.AddEvidence(model.Evidence{IntentID: owner.ID, Name: name, URI: name})
		if err != nil {
			t.Fatal(err)
		}
		fact, err := st.AddFact(model.Fact{IntentID: owner.ID, Kind: "host", Title: name, EvidenceIDs: []string{evidence.ID}})
		if err != nil {
			t.Fatal(err)
		}
		facts = append(facts, fact)
	}
	in, err := st.CreateIntent(model.Intent{
		Title: "引用证据", PinnedFactIDs: []string{facts[0].ID},
		Sources: []model.IntentSource{{Kind: model.IntentSourceFact, ID: facts[1].ID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	detail, found, err := BuildDetail(st, in.ID, true, true)
	if err != nil || !found || len(detail.Evidence) != len(facts) {
		t.Fatalf("detail evidence = %+v, found=%t, error=%v", detail.Evidence, found, err)
	}
	for _, proof := range detail.Evidence {
		if proof.Missing || len(proof.SourceFactIDs) != 1 {
			t.Fatalf("source evidence = %+v", proof)
		}
	}
	page, err := BuildLedger(st, true, "", "", 1)
	if err != nil || len(page.Intents) != 1 || page.Intents[0].ID != in.ID || page.Intents[0].Evidence != len(facts) {
		t.Fatalf("summary = %+v, error=%v", page, err)
	}
}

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
