package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestStructuredDeclarationWritesValidatesAndReturnsPremises(t *testing.T) {
	f := newDeclarationFixture(t)
	a := f.declare(t, nil)
	aID, _ := a["fact_id"].(string)
	if aID == "" {
		t.Fatal("fixture A not created")
	}
	b := f.declare(t, map[string]any{"declaration_id": "decl-b", "title": "前置 B"})
	bID, _ := b["fact_id"].(string)
	if bID == "" {
		t.Fatal("fixture B not created")
	}

	d := f.declare(t, map[string]any{
		"declaration_id": "decl-d", "title": "推导 D",
		"premises": []any{
			map[string]any{"fact_id": bID, "claim_version": 1},
			map[string]any{"fact_id": aID, "claim_version": 1},
			map[string]any{"fact_id": aID, "claim_version": 1},
		},
	})
	dID, _ := d["fact_id"].(string)
	dFact, ok := f.server.Store.FactByID(dID)
	premiseIDs := map[string]bool{}
	for _, p := range dFact.Premises {
		premiseIDs[p.FactID] = true
	}
	if !ok || !dFact.PremisesRecorded || len(dFact.Premises) != 2 ||
		!premiseIDs[aID] || !premiseIDs[bID] {
		t.Fatalf("D premises = %+v recorded=%v", dFact.Premises, dFact.PremisesRecorded)
	}
	raw, err := json.Marshal(dFact)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"premises_recorded":true`) || !strings.Contains(string(raw), `"claim_version":1`) {
		t.Fatalf("fact JSON does not expose premises: %s", raw)
	}
	again := f.declare(t, map[string]any{
		"declaration_id": "decl-d", "title": "推导 D",
		"premises": []any{
			map[string]any{"fact_id": aID, "claim_version": 1},
			map[string]any{"fact_id": bID, "claim_version": 1},
		},
	})
	if again["changed"] != false || again["fact_id"] != dID {
		t.Fatalf("reordered premises were not idempotent: %+v", again)
	}

	if _, err := f.server.Store.UpdateFact(aID, func(x *model.Fact) { x.Summary = "A 已更正" }); err != nil {
		t.Fatal(err)
	}
	e := f.declare(t, map[string]any{
		"declaration_id": "decl-e", "title": "引用历史版 E",
		"premises": []any{map[string]any{"fact_id": aID, "claim_version": 1}},
	})
	eID, _ := e["fact_id"].(string)
	eFact, _ := f.server.Store.FactByID(eID)
	if len(eFact.Premises) != 1 || eFact.Premises[0].FactID != aID || eFact.Premises[0].ClaimVersion != 1 {
		t.Fatalf("historical premise was rebound: %+v", eFact.Premises)
	}
	warnings, _ := e["warnings"].([]any)
	joined := ""
	if len(warnings) > 0 {
		if first, ok := warnings[0].(string); ok {
			joined = first
		}
	}
	if !strings.Contains(joined, aID) || !strings.Contains(joined, "v1") || !strings.Contains(joined, "v2") {
		t.Fatalf("historical premise warning = %v", e["warnings"])
	}

	for _, tc := range []struct {
		name  string
		extra map[string]any
		wants []string
	}{
		{"missing version", map[string]any{
			"declaration_id": "decl-bad-version", "title": "坏版本",
			"premises": []any{map[string]any{"fact_id": aID, "claim_version": 9}},
		}, []string{aID, "v9", "不存在", "v2"}},
		{"self reference", map[string]any{
			"declaration_id": "decl-d", "title": "推导 D",
			"premises": []any{map[string]any{"fact_id": dID, "claim_version": 1}},
		}, []string{dID, "自身"}},
		{"zero version", map[string]any{
			"declaration_id": "decl-zero", "title": "零版本",
			"premises": []any{map[string]any{"fact_id": aID, "claim_version": 0}},
		}, []string{aID, ">= 1", "claim_version"}},
		{"same fact two versions", map[string]any{
			"declaration_id": "decl-multi", "title": "多版本",
			"premises": []any{
				map[string]any{"fact_id": aID, "claim_version": 1},
				map[string]any{"fact_id": aID, "claim_version": 2},
			},
		}, []string{aID, "v1", "v2", "同一事实"}},
	} {
		body := map[string]any{
			"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
			"kind": "vuln", "summary": "坏前提", "confidence": "observed", "proof": "dynamic",
		}
		for key, value := range tc.extra {
			body[key] = value
		}
		rec := f.post(t, body)
		if rec.Code != 422 {
			t.Fatalf("%s: status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		var decoded struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("%s: decode response: %v", tc.name, err)
		}
		if decoded.Code != "invalid_declaration" {
			t.Fatalf("%s: response = %s", tc.name, rec.Body.String())
		}
		for _, want := range tc.wants {
			if !strings.Contains(decoded.Error, want) {
				t.Fatalf("%s: error %q missing %q", tc.name, decoded.Error, want)
			}
		}
	}
	if got, _ := f.server.Store.FactByID(dID); got.ClaimVersion != 1 || len(got.Premises) != 2 {
		t.Fatalf("rejected self-reference changed D: %+v", got)
	}
	for _, fact := range f.server.Store.ListFacts(f.intent.ID, 0) {
		switch fact.DeclarationID {
		case "decl-bad-version", "decl-zero", "decl-multi":
			t.Fatalf("rejected declaration stored a fact: %+v", fact)
		}
	}
}

func TestTaskBriefSchemaNamesPremisesAndKeepsFromFactIDsSemantics(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()
	for _, want := range []string{
		`"premises":[{"fact_id":"f_x","claim_version":1}]`,
		"`premises` 可选",
		"省略保留旧前提",
		"显式 `[]` 清空",
		"未记录推导依据",
		"事实不写 `from_fact_ids`",
		"同批",
	} {
		if !strings.Contains(handoff, want) {
			t.Fatalf("handoff schema missing %q:\n%s", want, handoff)
		}
	}
}
