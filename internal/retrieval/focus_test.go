package retrieval

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type focusFixture struct {
	s           *store.Store
	task        model.Intent
	required    model.Fact
	pinned      model.Fact
	reference   model.Fact
	provenance  model.Fact
	crossBranch model.Fact
	unrelated   model.Fact
}

func focusFixtures(t *testing.T) *focusFixture {
	t.Helper()
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	root, err := s.CreateIntent(model.Intent{Title: "root"})
	if err != nil {
		t.Fatal(err)
	}
	ancestor, err := s.CreateIntent(model.Intent{Title: "ancestor"})
	if err != nil {
		t.Fatal(err)
	}
	required, err := s.AddFact(model.Fact{IntentID: ancestor.ID, Kind: "cred", Title: "required", EntityRef: "host:web"})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := s.AddFact(model.Fact{IntentID: ancestor.ID, Kind: "service", Title: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	reference, err := s.AddFact(model.Fact{IntentID: ancestor.ID, Kind: "host", Title: "reference"})
	if err != nil {
		t.Fatal(err)
	}
	provenance, err := s.AddFact(model.Fact{IntentID: root.ID, Kind: "note", Title: "provenance"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateIntent(model.Intent{Title: "other branch"})
	if err != nil {
		t.Fatal(err)
	}
	crossBranch, err := s.AddFact(model.Fact{IntentID: other.ID, Kind: "host", Title: "same entity elsewhere", EntityRef: "host:web"})
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := s.AddFact(model.Fact{IntentID: other.ID, Kind: "note", Title: "unrelated"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(ancestor.ID, func(in *model.Intent) {
		in.FromFactIDs = []string{provenance.ID}
	}); err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateIntent(model.Intent{
		Title: "focus",

		FromFactIDs:    []string{required.ID},
		PinnedFactIDs:  []string{pinned.ID},
		ContextFactIDs: []string{reference.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &focusFixture{
		s: s, task: task, required: required, pinned: pinned, reference: reference,
		provenance: provenance, crossBranch: crossBranch, unrelated: unrelated,
	}
}

func focusVersionsOf(t *testing.T, s *store.Store) map[string]uint64 {
	t.Helper()
	_, version := s.ReadView()
	versions, err := s.FactVersionsAt(version)
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

func focusRowsByID(rows []FocusFact) map[string]FocusFact {
	out := make(map[string]FocusFact, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out
}

func hasReason(row FocusFact, reason string) bool {
	for _, got := range row.Reasons {
		if got == reason {
			return true
		}
	}
	return false
}

func TestFocusClassifiesByRecordedReference(t *testing.T) {
	f := focusFixtures(t)
	db, _ := f.s.ReadView()
	rows, err := FocusItems(db, f.task.ID, focusVersionsOf(t, f.s))
	if err != nil {
		t.Fatal(err)
	}
	byID := focusRowsByID(rows)
	cases := []struct {
		fact     model.Fact
		wantTemp string
		want     string
	}{
		{f.required, FocusHot, FocusReasonRequired},
		{f.pinned, FocusHot, FocusReasonPinned},
		{f.reference, FocusHot, FocusReasonReference},
		{f.provenance, FocusWarm, FocusReasonProvenance},
		{f.crossBranch, FocusWarm, FocusReasonSameEntity},
	}
	for _, c := range cases {
		row, ok := byID[c.fact.ID]
		if !ok {
			t.Fatalf("row %s missing", c.fact.ID)
		}
		if row.Temperature != c.wantTemp || !hasReason(row, c.want) {
			t.Fatalf("%s: temperature=%s reasons=%v, want %s with %s", c.fact.ID, row.Temperature, row.Reasons, c.wantTemp, c.want)
		}
	}
	if row := byID[f.unrelated.ID]; row.Temperature != FocusCold || len(row.Reasons) != 0 {
		t.Fatalf("unrelated row = %s %v, want cold with no reason", row.Temperature, row.Reasons)
	}
	rank := map[string]int{FocusHot: 0, FocusWarm: 1, FocusCold: 2}
	for i := 1; i < len(rows); i++ {
		prev, cur := rows[i-1], rows[i]
		if rank[prev.Temperature] > rank[cur.Temperature] ||
			(rank[prev.Temperature] == rank[cur.Temperature] && prev.ID > cur.ID) {
			t.Fatalf("unstable order at %d: %s(%s) then %s(%s)", i, prev.ID, prev.Temperature, cur.ID, cur.Temperature)
		}
	}
}

func TestUnrelatedNewFactsDoNotEvictOldHotPrerequisite(t *testing.T) {
	f := focusFixtures(t)
	for i := 0; i < 200; i++ {
		if _, err := f.s.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("noise %03d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	db, _ := f.s.ReadView()
	rows, err := FocusItems(db, f.task.ID, focusVersionsOf(t, f.s))
	if err != nil {
		t.Fatal(err)
	}
	hot := 0
	foundRequired := false
	for _, row := range rows {
		if row.Temperature == FocusHot {
			hot++
		}
		if row.ID == f.required.ID {
			foundRequired = row.Temperature == FocusHot && hasReason(row, FocusReasonRequired)
		}
	}
	if !foundRequired {
		t.Fatal("old required prerequisite was evicted or demoted by unrelated new facts")
	}
	if hot != 3 {
		t.Fatalf("hot count = %d, want 3 (required/pinned/reference)", hot)
	}
	if len(rows) != 206 {
		t.Fatalf("projection length = %d, want all 206 facts", len(rows))
	}
}

func TestColdLayerKeepsOldFactsQueryable(t *testing.T) {
	f := focusFixtures(t)
	old, err := f.s.AddFact(model.Fact{Kind: "note", Title: "old cold clue", Doc: "historical"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		if _, err := f.s.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("later %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := Focus(f.s, FocusQuery{Intent: f.task.ID, Layer: FocusCold, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if first.Hot != 3 {
		t.Fatalf("hot count on a cold page = %d, want 3", first.Hot)
	}
	if first.Total != first.Cold {
		t.Fatalf("cold total = %d, cold count = %d", first.Total, first.Cold)
	}
	seen := map[string]bool{}
	q := FocusQuery{Intent: f.task.ID, Layer: FocusCold, Limit: 10}
	for {
		page, err := Focus(f.s, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Facts {
			if row.Temperature != FocusCold {
				t.Fatalf("cold layer leaked a %s row", row.Temperature)
			}
			seen[row.ID] = true
		}
		if !page.HasMore {
			break
		}
		q.Cursor = page.NextCursor
	}
	if !seen[old.ID] {
		t.Fatal("old cold fact disappeared from the cold layer")
	}
	if len(seen) != first.Total {
		t.Fatalf("walked %d cold rows, want %d", len(seen), first.Total)
	}
}

func TestFocusRowCarriesTheRecordedScope(t *testing.T) {
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	scoped, err := s.AddFact(model.Fact{
		Kind: "note", Title: "接口无 token", Summary: "返回 163396",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/pw/base/getCroProvMedTreatment"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateIntent(model.Intent{Title: "scope fixture", FromFactIDs: []string{scoped.ID}})
	if err != nil {
		t.Fatal(err)
	}
	db, version := s.ReadView()
	versions, err := s.FactVersionsAt(version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := FocusItems(db, task.ID, versions)
	if err != nil {
		t.Fatal(err)
	}
	row := focusRowsByID(rows)[scoped.ID]
	if row.AppliesTo == nil || row.AppliesTo.Kind != model.ScopeEndpoint ||
		row.AppliesTo.Value != "/web/pw/base/getCroProvMedTreatment" {
		t.Fatalf("focus row scope = %+v, want the recorded endpoint scope", row.AppliesTo)
	}
}

func TestFocusMissingAndWithdrawnPremisesAreExplicit(t *testing.T) {
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	ok, _ := s.AddFact(model.Fact{Kind: "note", Title: "recorded"})
	withdrawn, _ := s.AddFact(model.Fact{Kind: "note", Title: "withdrawn"})
	if _, err := s.WithdrawFact(withdrawn.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateIntent(model.Intent{
		Title:       "missing premises",
		FromFactIDs: []string{ok.ID, "f_missing", withdrawn.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	db, version := s.ReadView()
	versions, err := s.FactVersionsAt(version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := FocusItems(db, task.ID, versions)
	if err != nil {
		t.Fatal(err)
	}
	byID := focusRowsByID(rows)
	if row := byID["f_missing"]; !row.Missing || row.Withdrawn || row.RecordVersion != nil || row.Temperature != FocusHot {
		t.Fatalf("missing premise row = %+v", row)
	}
	if row := byID[withdrawn.ID]; !row.Withdrawn || row.Missing || row.RecordVersion == nil || row.Temperature != FocusHot {
		t.Fatalf("withdrawn premise row = %+v", row)
	}
	if row := byID[ok.ID]; row.Missing || row.Withdrawn || row.RecordVersion == nil {
		t.Fatalf("recorded premise row = %+v", row)
	}
	if want := versions[ok.ID]; byID[ok.ID].RecordVersion == nil || *byID[ok.ID].RecordVersion != want {
		t.Fatalf("record version = %v, want %d", byID[ok.ID].RecordVersion, want)
	}
}

func TestFocusPagesStayFrozenWhileFactsChange(t *testing.T) {
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	task, _ := s.CreateIntent(model.Intent{Title: "frozen"})
	producer, _ := s.CreateIntent(model.Intent{Title: "frozen producer"})
	ids := []string{}
	for i := 0; i < 40; i++ {
		f, err := s.AddFact(model.Fact{IntentID: producer.ID, Kind: "note", Title: fmt.Sprintf("fact %02d", i), Doc: "original"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
	}
	if _, err := s.UpdateIntent(task.ID, func(in *model.Intent) { in.FromFactIDs = []string{ids[0]} }); err != nil {
		t.Fatal(err)
	}
	collect := func() []FocusFact {
		q := FocusQuery{Intent: task.ID, Layer: FocusCold, Limit: 5}
		out := []FocusFact{}
		for {
			page, err := Focus(s, q)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, page.Facts...)
			if !page.HasMore {
				return out
			}
			q.Cursor = page.NextCursor
		}
	}
	baseline := collect()
	if len(baseline) != 39 {
		t.Fatalf("baseline rows = %d, want 39 cold rows", len(baseline))
	}
	q := FocusQuery{Intent: task.ID, Layer: FocusCold, Limit: 5}
	first, err := Focus(s, q)
	if err != nil {
		t.Fatal(err)
	}
	got := append([]FocusFact{}, first.Facts...)
	if _, err := s.UpdateFact(ids[3], func(f *model.Fact) { f.Doc = "changed" }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFact(model.Fact{IntentID: task.ID, Kind: "note", Title: "after the cursor"}); err != nil {
		t.Fatal(err)
	}
	for first.HasMore {
		q.Cursor = first.NextCursor
		first, err = Focus(s, q)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, first.Facts...)
	}
	if !reflect.DeepEqual(got, baseline) {
		t.Fatal("pages moved under concurrent writes: snapshot was not frozen")
	}
	for _, row := range got {
		if row.RecordVersion == nil {
			t.Fatalf("row %s lost its record version", row.ID)
		}
	}
}

func TestFocusPagesAreByteBoundedAndProgress(t *testing.T) {
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	task, _ := s.CreateIntent(model.Intent{Title: "bytes"})
	longText := ""
	for i := 0; i < 200; i++ {
		longText += "长"
	}
	for i := 0; i < 40; i++ {
		if _, err := s.AddFact(model.Fact{IntentID: task.ID, Kind: "note", Title: longText, Summary: longText}); err != nil {
			t.Fatal(err)
		}
	}
	q := FocusQuery{Intent: task.ID, Layer: FocusCold, Limit: 50}
	pages := 0
	for {
		page, err := Focus(s, q)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if len(page.Facts) == 0 {
			t.Fatal("a page returned no rows before the end")
		}
		used := 0
		for _, row := range page.Facts {
			used += len(mustJSON(t, row))
		}
		if used > FocusPageBytes && len(page.Facts) > 1 {
			t.Fatalf("page %d is %d bytes over the %d budget", pages, used, FocusPageBytes)
		}
		if !page.HasMore {
			break
		}
		q.Cursor = page.NextCursor
	}
	if pages < 2 {
		t.Fatalf("byte budget was not exercised: %d page(s)", pages)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFocusSurfacesTheSameRecordedScope(t *testing.T) {
	s := ledger(t)
	t.Cleanup(func() { _ = s.Close() })
	mounted, err := s.AddFact(model.Fact{
		Kind: "note", Title: "匿名 /api/x 403",
		EntityRef: "host:10.0.0.5",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sameScope, err := s.AddFact(model.Fact{
		Kind: "note", Title: "带 token /api/x 200",
		EntityRef: "host:10.0.0.5",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sameHostOtherScope, err := s.AddFact(model.Fact{
		Kind: "note", Title: "/admin 越权",
		EntityRef: "host:10.0.0.5",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddFact(model.Fact{
		Kind: "note", Title: "别的主机",
		EntityRef: "host:10.0.0.9",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateIntent(model.Intent{Title: "same scope", FromFactIDs: []string{mounted.ID}})
	if err != nil {
		t.Fatal(err)
	}
	db, version := s.ReadView()
	versions, err := s.FactVersionsAt(version)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := FocusItems(db, task.ID, versions)
	if err != nil {
		t.Fatal(err)
	}
	byID := focusRowsByID(rows)
	if !hasReason(byID[sameScope.ID], FocusReasonSameScope) || byID[sameScope.ID].Temperature != FocusWarm {
		t.Fatalf("same scope row = %+v, want warm same_recorded_scope", byID[sameScope.ID])
	}
	if !hasReason(byID[sameHostOtherScope.ID], FocusReasonSameEntity) || hasReason(byID[sameHostOtherScope.ID], FocusReasonSameScope) {
		t.Fatalf("same host, other scope = %+v, want same entity only", byID[sameHostOtherScope.ID])
	}
	if hasReason(byID[other.ID], FocusReasonSameScope) {
		t.Fatalf("a different host's /api/x must not inherit the scope: %+v", byID[other.ID])
	}
}

func TestFocusRowExposesSelectionMetadataAndClearsItWhenWithheld(t *testing.T) {
	f := model.Fact{
		ID:                 "f_meta",
		Kind:               "note",
		Title:              "endpoint note",
		Summary:            "observed",
		EntityRef:          "host:10.0.0.5",
		Tags:               []string{"attempt", "result:blocked"},
		ClaimForm:          model.ClaimFormObservation,
		DeclaredConfidence: "observed",
		ConfidenceSource:   model.ValueSourceDeclared,
		Severity:           "high",
	}
	row := focusRow(f, map[string][]string{}, map[string]uint64{})
	if row.EntityRef != f.EntityRef || !reflect.DeepEqual(row.Tags, f.Tags) ||
		row.ClaimForm != f.ClaimForm || row.DeclaredConfidence != f.DeclaredConfidence ||
		row.ConfidenceState != model.ValueStateDeclared || row.Severity != f.Severity {
		t.Fatalf("focus row dropped selection metadata: %+v", row)
	}

	WithholdFocusFact(&row, model.WithheldWithdrawn, "withdrawn")
	if row.EntityRef != "" || row.Tags != nil || row.ClaimForm != "" ||
		row.DeclaredConfidence != "" || row.ConfidenceState != "" || row.Severity != "" {
		t.Fatalf("withheld focus row still exposes selection metadata: %+v", row)
	}
}
