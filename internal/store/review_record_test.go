package store

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestReviewFactAppendsWithoutTouchingTheFact(t *testing.T) {
	s := open(t)
	ev, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权读取", Summary: "普通用户可读 /admin", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	hookCalls := 0
	s.OnFact(func(model.Fact, []string) { hookCalls++ })
	historyBefore := len(s.History("fact", f.ID))

	rev, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-review", Notes: "实测复现"})
	if err != nil {
		t.Fatal(err)
	}
	if rev.ID == "" || rev.ClaimVersion != f.ClaimVersion || rev.ClaimHash != f.ClaimHash || rev.VerifierRun != "run-review" {
		t.Fatalf("record not bound to the judged assertion: %+v", rev)
	}
	if hookCalls != 0 {
		t.Fatalf("OnFact fired %d time(s) for a review record; a record is not a fact change", hookCalls)
	}
	if got := len(s.History("fact", f.ID)); got != historyBefore {
		t.Fatalf("review appended %d fact-history entries, want 0", got-historyBefore)
	}
	got, ok := s.FactByID(f.ID)
	if !ok {
		t.Fatal("fact vanished")
	}
	if got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash {
		t.Fatalf("claim moved: v%d %s -> v%d %s", f.ClaimVersion, f.ClaimHash[:8], got.ClaimVersion, got.ClaimHash[:8])
	}
	if got.Withdrawn() || got.RetractedBy != "" {
		t.Fatalf("review recorded a withdrawal: %+v", got)
	}
	if got.Summary != f.Summary || got.Title != f.Title {
		t.Fatalf("review rewrote the row: %+v", got)
	}
	if reviews := s.Reviews(f.ID); len(reviews) != 1 || reviews[0].ID != rev.ID {
		t.Fatalf("record not readable back: %+v", reviews)
	}
}

func TestReviewFactRefusesAWithdrawnFact(t *testing.T) {
	s := open(t)
	ev, err := s.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "作废观察", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(f.ID, "operator", "", "不是真实观察"); err != nil {
		t.Fatal(err)
	}
	hookCalls := 0
	s.OnFact(func(model.Fact, []string) { hookCalls++ })

	_, err = s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-review"})
	if err == nil {
		t.Fatal("a withdrawn fact was reviewed")
	}
	if !strings.Contains(err.Error(), "已撤回") {
		t.Fatalf("refusal does not explain the withdrawal: %v", err)
	}
	if reviews := s.Reviews(f.ID); len(reviews) != 0 {
		t.Fatalf("refused review left %d records", len(reviews))
	}
	if hookCalls != 0 {
		t.Fatalf("refused review still fired OnFact %d time(s)", hookCalls)
	}
	if got, _ := s.FactByID(f.ID); !got.Withdrawn() {
		t.Fatalf("refused review cleared the withdrawal: %+v", got)
	}
}

func TestNeedsEvidenceAndPassCoexistAndCurrentProofReadsTheLatestPass(t *testing.T) {
	s := open(t)
	ev, err := s.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "cred", Title: "默认口令", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "needs_evidence", Notes: "还差原始截图"}); err != nil {
		t.Fatal(err)
	}
	pass, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-replay", Notes: "重放通过"})
	if err != nil {
		t.Fatal(err)
	}
	reviews := s.Reviews(f.ID)
	if len(reviews) != 2 {
		t.Fatalf("records = %d, want both verdicts kept: %+v", len(reviews), reviews)
	}
	proof, ok := model.CurrentProof(f, reviews)
	if !ok || proof.ID != pass.ID || proof.Verdict != "pass" {
		t.Fatalf("current proof = %+v (ok=%v), want the pass %s", proof, ok, pass.ID)
	}

	corrected, err := s.UpdateFact(f.ID, func(row *model.Fact) { row.Summary = "更正后的断言" })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := model.CurrentProof(corrected, s.Reviews(f.ID)); ok {
		t.Fatal("a v1 pass still proves the corrected v2 assertion")
	}
}

func TestReviewEligibleIsKindAndWithdrawalOnly(t *testing.T) {
	s := open(t)
	cases := []struct {
		kind      string
		withdrawn bool
		want      bool
	}{
		{kind: "vuln", want: true},
		{kind: "cred", want: true},
		{kind: "vuln", withdrawn: true, want: false},
		{kind: "host", want: false},
		{kind: "note", want: false},
	}
	for _, tc := range cases {
		f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: tc.kind, Title: "row-" + tc.kind})
		if err != nil {
			t.Fatal(err)
		}
		if tc.withdrawn {
			if _, err := s.WithdrawFact(f.ID, "operator", "", "撤回"); err != nil {
				t.Fatal(err)
			}
			f, _ = s.FactByID(f.ID)
		}
		if got := ReviewEligible(f); got != tc.want {
			t.Fatalf("%s withdrawn=%v: ReviewEligible = %v, want %v", tc.kind, tc.withdrawn, got, tc.want)
		}
	}
}
