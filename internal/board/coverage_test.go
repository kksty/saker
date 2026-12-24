package board

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestCoverageSummaryAndBlindSpots(t *testing.T) {
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}},
		},
		Facts: []model.Fact{
			{
				ID:          "f-tested",
				EntityRef:   "host:10.0.0.5",
				AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/a"},
				ClaimForm:   model.ClaimFormObservation,
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"},
				CreatedAt:   seen,
			},
			{
				ID:        "f-scope-b",
				EntityRef: "host:10.0.0.5",
				AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/b"},
				CreatedAt: seen.Add(-time.Hour),
			},
			{
				ID:        "f-scope-c",
				EntityRef: "host:10.0.0.5",
				AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/c"},
				CreatedAt: seen.Add(-2 * time.Hour),
			},
		},
	}

	v := BuildFromDB(db, 20)

	if v.CoverageSummary == nil {
		t.Fatal("coverage_summary is nil for three discovered cells")
	}
	if got := *v.CoverageSummary; got.Tested != 1 || got.Untested != 2 || got.Hosts != 1 {
		t.Fatalf("coverage summary = %+v, want 1 tested / 2 untested / 1 host", got)
	}
	if len(v.CoverageBlindSpots) != 2 {
		t.Fatalf("blind spots = %+v, want /web/b and /web/c", v.CoverageBlindSpots)
	}
	want := []CoverageBlindSpot{
		{Host: "10.0.0.5", SelectorKind: model.ScopeEndpoint, Selector: "/web/b", Fact: "f-scope-b"},
		{Host: "10.0.0.5", SelectorKind: model.ScopeEndpoint, Selector: "/web/c", Fact: "f-scope-c"},
	}
	for i, got := range v.CoverageBlindSpots {
		if got != want[i] {
			t.Fatalf("blind spot %d = %+v, want %+v", i, got, want[i])
		}
	}
	if len(v.Coverage) != 0 {
		t.Fatalf("scope cells changed the host coverage map: %+v", v.Coverage)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"coverage_summary"`, `"coverage_blind_spots"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("board JSON is missing %s: %s", key, raw)
		}
	}
}

func TestEmptyLedgerKeepsBoardJSONShape(t *testing.T) {
	v := BuildFromDB(store.DB{}, 20)
	if v.CoverageSummary != nil || v.CoverageBlindSpots != nil {
		t.Fatalf("empty ledger claims coverage: summary=%+v spots=%+v", v.CoverageSummary, v.CoverageBlindSpots)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	for _, key := range []string{"coverage_summary", "coverage_blind_spots", `"coverage":`} {
		if strings.Contains(js, key) {
			t.Fatalf("empty ledger JSON gained %q: %s", key, js)
		}
	}
	for _, key := range []string{`"intents"`, `"facts"`, `"recent_findings"`, `"recent_notes"`, `"done_intents"`} {
		if !strings.Contains(js, key) {
			t.Fatalf("existing board field %q disappeared: %s", key, js)
		}
	}
}

func TestForPromptKeepsOnlyTenCoverageBlindSpots(t *testing.T) {
	spots := make([]CoverageBlindSpot, 12)
	for i := range spots {
		spots[i] = CoverageBlindSpot{
			Host:         "10.0.0.5",
			SelectorKind: model.ScopeEndpoint,
			Selector:     "/route/" + string(rune('a'+i)),
			Fact:         "f_" + string(rune('a'+i)),
		}
	}
	v := View{
		CoverageSummary:    &CoverageSummary{Tested: 3, Untested: 12, Hosts: 1},
		CoverageBlindSpots: spots,
	}

	got := ForPrompt(v)

	if len(got.CoverageBlindSpots) != CoverageBlindSpotLimit {
		t.Fatalf("prompt blind spots = %d, want %d", len(got.CoverageBlindSpots), CoverageBlindSpotLimit)
	}
	for i, spot := range got.CoverageBlindSpots {
		if spot != spots[i] {
			t.Fatalf("prompt blind spot %d = %+v, want %+v", i, spot, spots[i])
		}
	}
	if got.CoverageSummary == nil || *got.CoverageSummary != (CoverageSummary{Tested: 3, Untested: 12, Hosts: 1}) {
		t.Fatalf("prompt summary = %+v, want the counts preserved", got.CoverageSummary)
	}
	if len(v.CoverageBlindSpots) != 12 {
		t.Fatal("ForPrompt mutated the API/console view")
	}
}
