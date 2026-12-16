package api

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A denied request has to read in the order the reader asks it: on which scope,
// under which recorded conditions, with what result — and only then the prose.
// Before this, the summary came first and the recorded result tag sat in the
// evidence tail, so a 403 note read as a sentence and hid the condition it was
// actually observed under.
func TestRenderFactScopeConditionsResultBeforeSummary(t *testing.T) {
	f := model.Fact{
		ID:        "f_403",
		Kind:      "note",
		Title:     "匿名 GET /admin 被拒",
		Summary:   "SUMMARY-AFTER-RESULT",
		EntityRef: "host:10.0.0.5",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:      []string{"attempt", "result:denied"},
		// Conditions only render when the row has evidence, which is the row
		// shape this test pins.
		EvidenceIDs: []string{"ev_anon"},
	}

	got := renderFact(f, "auth=anonymous request=GET /admin")
	for _, want := range []string{
		"作用域：endpoint:/admin",
		"auth=anonymous",
		"request=GET /admin",
		"结果：denied",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendering missing %q:\n%s", want, got)
		}
	}

	scope := strings.Index(got, "作用域：endpoint:/admin")
	condition := strings.Index(got, "auth=anonymous")
	result := strings.Index(got, "结果：denied")
	summary := strings.Index(got, "SUMMARY-AFTER-RESULT")
	if scope < 0 || condition < 0 || result < 0 || summary < 0 {
		t.Fatalf("render order pieces missing:\n%s", got)
	}
	if !(scope < condition && condition < result && result < summary) {
		t.Fatalf("scope=%d condition=%d result=%d summary=%d, want scope → conditions → result → summary:\n%s",
			scope, condition, result, summary, got)
	}

	// A row with no recorded result must not gain a "结果：" line: absent stays
	// absent, it is not rendered as an empty verdict.
	noResult := f
	noResult.Tags = []string{"attempt"}
	if plain := renderFact(noResult, "auth=anonymous"); strings.Contains(plain, "结果：") {
		t.Fatalf("row without result:* tag rendered a result line:\n%s", plain)
	}
}

// The form label reports what the writer declared and what the evidence
// enumerates; it never changes whether the conclusion holds. The premise path
// matters here: conditions come from the evidence rows, de-duplicated, so two
// evidence rows captured under the same condition count as one.
func TestRenderFactClaimFormLabels(t *testing.T) {
	db := testDB()
	db.Evidence = []model.Evidence{
		{ID: "e_open", RunID: "r_1", IntentID: "in_new", Name: "open.txt", URI: "in_new/raw/open.txt"},
		{
			ID: "e_anon", RunID: "r_1", IntentID: "in_new", Name: "anon.txt", URI: "in_new/raw/anon.txt",
			Conditions: &model.EvidenceConditions{
				Auth:    model.AuthAnonymous,
				Request: &model.EvidenceRequest{Method: "GET", Path: "/admin"},
			},
		},
		{
			ID: "e_token", RunID: "r_1", IntentID: "in_new", Name: "token.txt", URI: "in_new/raw/token.txt",
			Conditions: &model.EvidenceConditions{
				Auth:    model.AuthToken,
				Request: &model.EvidenceRequest{Method: "GET", Path: "/admin"},
			},
		},
	}
	db.Facts = []model.Fact{
		{
			ID: "f_gen_open", Kind: "vuln", Title: "未枚举条件的泛化",
			Summary: "GEN-OPEN", ClaimForm: model.ClaimFormGeneralization,
			DeclaredConfidence: "observed", EvidenceIDs: []string{"e_open"},
		},
		{
			ID: "f_gen_enum", Kind: "vuln", Title: "两条条件枚举的泛化",
			Summary: "GEN-ENUM", ClaimForm: model.ClaimFormGeneralization,
			DeclaredConfidence: "observed", EvidenceIDs: []string{"e_anon", "e_token"},
		},
		{
			ID: "f_hyp", Kind: "vuln", Title: "只是假设",
			Summary: "HYP", ClaimForm: model.ClaimFormHypothesis,
			DeclaredConfidence: "inferred", EvidenceIDs: []string{"e_open"},
		},
	}
	db.Intents[0].FromFactIDs = []string{"f_gen_open", "f_gen_enum", "f_hyp"}

	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"【泛化：未枚举】",
		"【泛化：已枚举 2 个条件】",
		"【假设】",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("premise row missing form label %q:\n%s", want, p)
		}
	}
	if strings.Count(p, "【泛化：未枚举】") != 1 {
		t.Fatalf("the enumerated generalization was also marked 未枚举:\n%s", p)
	}

	// A row with no declared form is marked 形态未声明; an explicit observation
	// carries no form label.
	legacy := model.Fact{ID: "f_legacy", Kind: "vuln", Title: "旧观察"}
	if got := renderFact(legacy); !strings.Contains(got, "【形态未声明】") ||
		strings.Contains(got, "【泛化") || strings.Contains(got, "【假设】") {
		t.Fatalf("undeclared row label wrong:\n%s", got)
	}
	explicit := model.Fact{ID: "f_obs", Kind: "vuln", Title: "显式见证", ClaimForm: model.ClaimFormObservation}
	if got := renderFact(explicit); strings.Contains(got, "【形态未声明】") || strings.Contains(got, "【泛化") || strings.Contains(got, "【假设】") {
		t.Fatalf("explicit observation gained a form label:\n%s", got)
	}

	// Two evidence rows under the same recorded conditions are one condition:
	// the count is de-duplicated, not the evidence-row count.
	sameConditions := model.Fact{
		ID: "f_dup", Kind: "vuln", Title: "同条件两次", ClaimForm: model.ClaimFormGeneralization,
		EvidenceIDs: []string{"e_anon", "e_anon_2"},
	}
	if got := renderFact(sameConditions, "auth=anonymous request=GET /admin", "auth=anonymous request=GET /admin"); !strings.Contains(got, "【泛化：未枚举】") {
		t.Fatalf("duplicate conditions counted as two:\n%s", got)
	}
}
