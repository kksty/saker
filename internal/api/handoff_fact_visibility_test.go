package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The handoff brief is an ordinary dispatch's fact view, not a second rendering
// rule: a live assertion reads its body, a withdrawn one keeps its identity but
// not its text, and a changed claim is called out instead of printed. The id and
// claim version stay in every case.
func TestHandoffFactsUseTheSameVisibilityRuleAsDispatch(t *testing.T) {
	fact := model.Fact{
		ID: "f_1", Kind: "vuln", Title: "疑似越权", Summary: "LIVE-BODY",
		ClaimVersion: 3, EvidenceIDs: []string{"e_1"},
	}
	db := store.DB{
		Facts: []model.Fact{fact},
		Evidence: []model.Evidence{
			{ID: "e_1", URI: "cases/x/e_1.txt"},
		},
	}
	h := model.Handoff{
		Facts:             []string{fact.ID},
		FactVersions:      map[string]uint64{fact.ID: 2},
		FactClaimVersions: map[string]uint64{fact.ID: fact.ClaimVersion},
	}

	got := handoffSection(db, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	for _, want := range []string{fact.ID, "断言 v3", "LIVE-BODY"} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff lost %q:\n%s", want, got)
		}
	}
	// A fact has no review state to print: the one state word is the withdrawal
	// marker, and a live row must not carry it.
	if strings.Contains(got, "已撤回") {
		t.Fatalf("a live cited fact reads as withdrawn:\n%s", got)
	}

	// The claim moved after the handoff was written: name the versions and tell
	// the reader to re-read by id, never print the old body as if it still held.
	moved := h
	moved.FactClaimVersions = map[string]uint64{fact.ID: 2}
	got = handoffSection(db, model.Intent{ID: "in_1"}, moved, handoffAuthorization{})
	if !strings.Contains(got, "引用已过期") || !strings.Contains(got, "当前断言 v3") {
		t.Fatalf("a changed claim is not called out:\n%s", got)
	}
	if strings.Contains(got, "LIVE-BODY") {
		t.Fatalf("a changed claim printed the current body:\n%s", got)
	}

	// Withdrawal is the same class: keep the receipt's identity, do not present
	// the retracted text as usable.
	withdrawn := fact
	retractedAt := time.Now()
	withdrawn.RetractedAt = &retractedAt
	withdrawnDB := store.DB{Facts: []model.Fact{withdrawn}, Evidence: db.Evidence}
	got = handoffSection(withdrawnDB, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	if !strings.Contains(got, "已撤回") || strings.Contains(got, "LIVE-BODY") {
		t.Fatalf("a withdrawn cited fact was presented as usable:\n%s", got)
	}
}

// A handoff snapshot can cite a fact whose only support was a live URL or a
// file that is now gone; those citations live in Refs. The handoff renders the
// same fact row as dispatch, so it must name them as citations without a
// registered original (not as "未声明证据"), and a withdrawn cited fact must not
// expose its refs.
func TestHandoffFactsShowRefsWithoutPretendingTheyAreEvidence(t *testing.T) {
	urlFact := model.Fact{
		ID: "f_url", Kind: "vuln", Title: "只在线上", ClaimVersion: 1,
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target.example/admin"}},
	}
	missingFact := model.Fact{
		ID: "f_missing", Kind: "vuln", Title: "文件已丢失", ClaimVersion: 1,
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}},
	}
	db := store.DB{Facts: []model.Fact{urlFact, missingFact}}
	h := model.Handoff{
		Facts:             []string{urlFact.ID, missingFact.ID},
		FactClaimVersions: map[string]uint64{urlFact.ID: 1, missingFact.ID: 1},
	}
	got := handoffSection(db, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	for _, want := range []string{
		"引用：另有 1 项引用无已登记原件（不计入已登记证据）：url:https://target.example/admin",
		"引用：另有 1 项引用无已登记原件（不计入已登记证据）：file:raw/missing.txt",
		"证据：已登记 0 条",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "未声明证据") {
		t.Fatalf("handoff called a cited-ref fact 未声明证据:\n%s", got)
	}

	retractedAt := time.Now()
	withdrawn := urlFact
	withdrawn.RetractedAt = &retractedAt
	withdrawnDB := store.DB{Facts: []model.Fact{withdrawn}}
	got = handoffSection(withdrawnDB, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	if strings.Contains(got, "https://target.example/admin") || strings.Contains(got, "引用：") {
		t.Fatalf("handoff exposed refs for a withdrawn fact:\n%s", got)
	}
}
