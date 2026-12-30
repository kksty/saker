package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizePremisesSortsDedupesAndRejectsUnusableRefs(t *testing.T) {
	got, reason := NormalizePremises([]Premise{{FactID: " f_b ", ClaimVersion: 2}, {FactID: "f_a", ClaimVersion: 1}, {FactID: "f_b", ClaimVersion: 2}})
	if reason != "" || len(got) != 2 || got[0] != (Premise{FactID: "f_a", ClaimVersion: 1}) || got[1] != (Premise{FactID: "f_b", ClaimVersion: 2}) {
		t.Fatalf("normalized = %+v reason=%q", got, reason)
	}
	if !SamePremises(got, []Premise{{FactID: "f_a", ClaimVersion: 1}, {FactID: "f_b", ClaimVersion: 2}}) {
		t.Fatal("same normalized premises compared unequal")
	}
	for _, tc := range []struct {
		name  string
		in    []Premise
		wants []string
	}{
		{"empty fact id", []Premise{{FactID: " ", ClaimVersion: 1}}, []string{"fact_id"}},
		{"zero version", []Premise{{FactID: "f_a", ClaimVersion: 0}}, []string{"f_a", "claim_version", ">= 1"}},
		{"same fact different versions", []Premise{{FactID: "f_a", ClaimVersion: 1}, {FactID: "f_a", ClaimVersion: 2}}, []string{"f_a", "v1", "v2", "同一事实"}},
	} {
		_, reason := NormalizePremises(tc.in)
		if reason == "" {
			t.Fatalf("%s: expected rejection", tc.name)
		}
		for _, want := range tc.wants {
			if !strings.Contains(reason, want) {
				t.Fatalf("%s: reason %q missing %q", tc.name, reason, want)
			}
		}
	}
}

func TestFactJSONDistinguishesOmittedEmptyAndRecordedPremises(t *testing.T) {
	legacy, err := json.Marshal(Fact{ID: "f_legacy", Kind: "note", Summary: "旧断言"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacy), "premises") {
		t.Fatalf("legacy fact grew premises fields: %s", legacy)
	}
	empty, err := json.Marshal(Fact{ID: "f_empty", Kind: "note", Summary: "显式空", PremisesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), `"premises":[]`) || !strings.Contains(string(empty), `"premises_recorded":true`) {
		t.Fatalf("explicit empty premises JSON = %s", empty)
	}
	recorded, err := json.Marshal(Fact{
		ID: "f_recorded", Kind: "note", Summary: "有前提",
		PremisesRecorded: true, Premises: []Premise{{FactID: "f_a", ClaimVersion: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recorded), `"premises":[{"fact_id":"f_a","claim_version":1}]`) ||
		!strings.Contains(string(recorded), `"premises_recorded":true`) {
		t.Fatalf("recorded premises JSON = %s", recorded)
	}
	withheld, err := json.Marshal(Fact{
		ID: "f_hidden", Kind: "note", PremisesRecorded: true, Premises: []Premise{{FactID: "f_a", ClaimVersion: 1}},
		Withheld: &FactWithheld{Reason: WithheldAssertionChanged},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withheld), "premises") || strings.Contains(string(withheld), "f_a") {
		t.Fatalf("withheld fact leaked premises: %s", withheld)
	}
}
