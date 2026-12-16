package retrieval

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// sessionSemanticEmbedder gives the fixture rows distinct vectors so paging
// order is deterministic without depending on generated fact IDs: beta wins
// (1.0), gamma is second (0.96), alpha is last (0.8) for the query "shared".
// The query text contains none of the three words, so it gets the default
// vector {0.8, 0.6}.
type sessionSemanticEmbedder struct{}

func (sessionSemanticEmbedder) Key() string  { return "session-semantic-fixture" }
func (sessionSemanticEmbedder) Name() string { return "fixture" }
func (sessionSemanticEmbedder) Embed(_ context.Context, texts []string) ([][]float32, EmbeddingUsage, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		v := []float32{0.8, 0.6}
		switch {
		case strings.Contains(text, "alpha"):
			v = []float32{1, 0}
		case strings.Contains(text, "beta"):
			v = []float32{0.8, 0.6}
		case strings.Contains(text, "gamma"):
			v = []float32{0.6, 0.8}
		}
		out[i] = v
	}
	return out, EmbeddingUsage{Tokens: len(texts), Requests: 1}, nil
}

// indexSemanticFixtureAll walks the whole index cursor so a session query does
// not fail with IndexIncomplete for reasons unrelated to the regression under
// test.
func indexSemanticFixtureAll(t *testing.T, s *store.Store, e Embedder) {
	t.Helper()
	cursor := ""
	for {
		page, err := IndexFacts(context.Background(), s, e, cursor)
		if err != nil {
			t.Fatalf("IndexFacts: %v", err)
		}
		if !page.HasMore {
			return
		}
		cursor = page.NextCursor
	}
}

func semanticFixtureIntent(t *testing.T, s *store.Store, title string) model.Intent {
	t.Helper()
	in, err := s.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func factIDSet(facts []model.Fact) map[string]bool {
	out := map[string]bool{}
	for _, f := range facts {
		out[f.ID] = true
	}
	return out
}

func withheldIDs(facts []model.Fact) map[string]bool {
	out := map[string]bool{}
	for _, f := range facts {
		if f.Withheld != nil {
			out[f.ID] = true
		}
	}
	return out
}

func assertSameSet(t *testing.T, what string, got, want map[string]bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for id := range want {
		if !got[id] {
			t.Fatalf("%s = %v, missing %s", what, got, id)
		}
	}
}

// TestSessionSemanticMatchesLexicalOnWithheldHits compares the semantic session
// path with the lexical session path on the same frozen scene: a withdrawn row
// must still count in total and return a withheld placeholder, and kind/intent/
// status/tag filters must use the snapshot row, not the live-masked placeholder
// (whose tags/intent/claim hash are cleared).
func TestSessionSemanticMatchesLexicalOnWithheldHits(t *testing.T) {
	s := ledger(t)
	e := sessionSemanticEmbedder{}
	inA := semanticFixtureIntent(t, s, "intent A")
	inB := semanticFixtureIntent(t, s, "intent B")
	f1, err := s.AddFact(model.Fact{
		IntentID: inA.ID, Kind: "note", Title: "shared alpha old-title-one",
		Summary: "old-summary-alpha-marker", Doc: "old-doc-alpha-marker",
		Tags: []string{"keep", "old-tag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := s.AddFact(model.Fact{
		IntentID: inA.ID, Kind: "note", Title: "shared beta old-title-two",
		Summary: "beta body", Tags: []string{"keep"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f3, err := s.AddFact(model.Fact{
		IntentID: inB.ID, Kind: "vuln", Title: "shared gamma old-title-three",
		Summary: "gamma body", Tags: []string{"other"},
	})
	if err != nil {
		t.Fatal(err)
	}
	indexSemanticFixtureAll(t, s, e)

	// Withdraw the alpha row after indexing. Its frozen snapshot row still
	// matches "shared"; the live row projects to a withheld placeholder.
	if _, err := s.WithdrawFact(f1.ID, "test", "", "fixture withdrawal"); err != nil {
		t.Fatal(err)
	}

	oldMarkers := map[string][]string{
		f1.ID: {"old-title-one", "old-summary-alpha-marker", "old-doc-alpha-marker", "old-tag"},
		f2.ID: {"old-title-two"},
		f3.ID: {"old-title-three"},
	}
	cases := []struct {
		name         string
		kind         string
		intent       string
		status       string
		tag          string
		wantTotal    int
		wantWithheld map[string]bool
	}{
		{
			name: "no filter counts the withheld hit", wantTotal: 3,
			wantWithheld: map[string]bool{f1.ID: true},
		},
		{
			name: "kind uses the snapshot row", kind: "note", wantTotal: 2,
			wantWithheld: map[string]bool{f1.ID: true},
		},
		{
			name: "intent uses the snapshot row", intent: inA.ID, wantTotal: 2,
			wantWithheld: map[string]bool{f1.ID: true},
		},
		{
			name: "tag uses the snapshot row", tag: "keep", wantTotal: 2,
			wantWithheld: map[string]bool{f1.ID: true},
		},
		{
			name: "status=active follows the frozen snapshot", status: FactStatusActive, wantTotal: 2,
			wantWithheld: map[string]bool{},
		},
		{
			name: "status=withdrawn returns the frozen match as a placeholder", status: FactStatusWithdrawn, wantTotal: 1,
			wantWithheld: map[string]bool{f1.ID: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := FactQuery{
				Session: true, Q: "shared", Kind: tc.kind, Intent: tc.intent,
				Status: tc.status, Tag: tc.tag, Limit: 50,
			}
			lex, err := Facts(s, base)
			if err != nil {
				t.Fatalf("lexical Facts: %v", err)
			}
			if lex.Total != tc.wantTotal {
				t.Fatalf("lexical total=%d, want %d", lex.Total, tc.wantTotal)
			}
			assertSameSet(t, "lexical withheld IDs", withheldIDs(lex.Facts), tc.wantWithheld)
			if lex.Query == nil || lex.Query.Q != "shared" || lex.Query.Mode != "lexical" ||
				lex.Query.Kind != tc.kind || lex.Query.Intent != tc.intent ||
				lex.Query.Status != tc.status || lex.Query.Tag != tc.tag ||
				lex.Query.Sort != "" || lex.Query.Order != "newest" {
				t.Fatalf("lexical query echo = %+v", lex.Query)
			}

			for _, mode := range []string{"semantic", "hybrid"} {
				semanticQ := base
				semanticQ.Mode = mode
				sem, err := SemanticFacts(context.Background(), s, semanticQ, e)
				if err != nil {
					t.Fatalf("%s SemanticFacts: %v", mode, err)
				}
				if sem.Total != tc.wantTotal {
					t.Fatalf("%s total=%d, want %d", mode, sem.Total, tc.wantTotal)
				}
				if len(sem.Facts) != len(lex.Facts) {
					t.Fatalf("%s row count=%d, lexical=%d", mode, len(sem.Facts), len(lex.Facts))
				}
				assertSameSet(t, mode+" IDs", factIDSet(sem.Facts), factIDSet(lex.Facts))
				assertSameSet(t, mode+" withheld IDs", withheldIDs(sem.Facts), tc.wantWithheld)
				if sem.Search == nil || !sem.Search.Complete || sem.Search.Mode != mode {
					t.Fatalf("%s search status = %+v", mode, sem.Search)
				}
				if sem.Search.Indexed != tc.wantTotal || sem.Search.Total != tc.wantTotal {
					t.Fatalf("%s search indexed=%d total=%d, want %d", mode, sem.Search.Indexed, sem.Search.Total, tc.wantTotal)
				}
				// Effective query echo: every path reports what it applied.
				if sem.Query == nil || sem.Query.Q != "shared" || sem.Query.Mode != mode ||
					sem.Query.Kind != tc.kind || sem.Query.Intent != tc.intent ||
					sem.Query.Status != tc.status || sem.Query.Tag != tc.tag ||
					sem.Query.Sort != "" || sem.Query.Order != mode+"_rank" {
					t.Fatalf("%s query echo = %+v", mode, sem.Query)
				}
				if sem.Search.Query == nil || *sem.Search.Query != *sem.Query {
					t.Fatalf("%s search query echo = %+v, want %+v", mode, sem.Search.Query, sem.Query)
				}

				for _, row := range sem.Facts {
					if row.Withheld == nil {
						continue
					}
					if row.Title != "" || row.Summary != "" || row.Doc != "" || len(row.Tags) != 0 || row.IntentID != "" {
						t.Fatalf("%s withheld row leaked assertion identity: %+v", mode, row)
					}
					if row.ClaimVersion != 0 || row.ClaimHash != "" || len(row.EvidenceIDs) != 0 || row.ObservedAt != nil {
						t.Fatalf("%s withheld row kept assertion metadata: %+v", mode, row)
					}
					if _, ok := sem.Matches[row.ID]; ok {
						t.Fatalf("%s withheld row %s was exposed through matches: %+v", mode, row.ID, sem.Matches)
					}
					raw, err := json.Marshal(row)
					if err != nil {
						t.Fatal(err)
					}
					for _, marker := range oldMarkers[row.ID] {
						if strings.Contains(string(raw), marker) {
							t.Fatalf("%s withheld row JSON leaked %q: %s", mode, marker, raw)
						}
					}
				}
				for id := range tc.wantWithheld {
					row := findFact(sem.Facts, id)
					if row == nil || row.Withheld == nil {
						t.Fatalf("%s withheld row %s missing: %+v", mode, id, sem.Facts)
					}
				}
			}
		})
	}
}

// TestSessionSemanticCursorSurvivesWithdrawAndCorrection pins the cursor rule:
// the first page freezes the snapshot. Withdrawing the first-page row and
// revising the second-page row afterwards must not drop either row from total,
// must not move the page offset, and must not turn the next page into
// IndexIncomplete. The second page returns the revised row as a placeholder.
func TestSessionSemanticCursorSurvivesWithdrawAndCorrection(t *testing.T) {
	s := ledger(t)
	e := sessionSemanticEmbedder{}
	in := semanticFixtureIntent(t, s, "cursor intent")
	alpha, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared alpha first",
		Summary: "alpha original body", Doc: "alpha original doc",
	})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared beta second",
		Summary: "beta original body",
	})
	if err != nil {
		t.Fatal(err)
	}
	gamma, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared gamma third",
		Summary: "gamma original body", Doc: "gamma original doc",
	})
	if err != nil {
		t.Fatal(err)
	}
	indexSemanticFixtureAll(t, s, e)

	q := FactQuery{Session: true, Q: "shared", Mode: "semantic", Limit: 1}
	first, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Facts) != 1 || first.Facts[0].ID != beta.ID || first.Total != 3 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first page = %+v, want beta first of 3", first)
	}

	// Mutate both the row already shown and the next row after the cursor.
	if _, err := s.WithdrawFact(beta.ID, "test", "", "fixture withdrawal"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(gamma.ID, func(f *model.Fact) {
		f.Summary = "gamma revised body"
		f.Doc = "gamma revised doc"
	}); err != nil {
		t.Fatal(err)
	}

	q.Cursor = first.NextCursor
	second, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("second page after mutations: %v", err)
	}
	if len(second.Facts) != 1 || second.Facts[0].ID != gamma.ID || second.Total != 3 || !second.HasMore {
		t.Fatalf("second page = %+v, want gamma at its frozen position with total 3", second)
	}
	row := second.Facts[0]
	if row.Withheld == nil || row.Withheld.Reason != model.WithheldAssertionChanged {
		t.Fatalf("revised row = %+v, want assertion_changed placeholder", row)
	}
	if row.Withdrawn() {
		t.Fatalf("assertion_changed row was marked withdrawn: %+v", row)
	}
	if row.Title != "" || row.Summary != "" || row.Doc != "" || row.ClaimVersion != 0 || row.IntentID != "" {
		t.Fatalf("revised withheld row leaked content/metadata: %+v", row)
	}
	if _, ok := second.Matches[row.ID]; ok {
		t.Fatalf("revised withheld row exposed match metadata: %+v", second.Matches)
	}
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"gamma original body", "gamma revised body", "gamma original doc", "gamma revised doc", "shared gamma"} {
		if strings.Contains(string(raw), marker) {
			t.Fatalf("second page leaked %q: %s", marker, raw)
		}
	}
	if second.Search == nil || !second.Search.Complete || second.Search.Indexed != 3 || second.Search.Total != 3 {
		t.Fatalf("second search status = %+v", second.Search)
	}

	q.Cursor = second.NextCursor
	third, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("third page: %v", err)
	}
	if len(third.Facts) != 1 || third.Facts[0].ID != alpha.ID || third.Total != 3 || third.HasMore {
		t.Fatalf("third page = %+v, want alpha last with total 3", third)
	}
	if third.Facts[0].Withheld != nil || third.Facts[0].Title != "shared alpha first" {
		t.Fatalf("unchanged row was masked or lost its frozen title: %+v", third.Facts[0])
	}
}

// A correction to the row already returned on page 1 must not remove that row
// from the frozen matching set and push page 2's row out of reach. It is the
// same frozen-position rule as the lexical cursor test, on the semantic path.
func TestSessionSemanticCursorSurvivesCorrectionOnFirstPage(t *testing.T) {
	s := ledger(t)
	e := sessionSemanticEmbedder{}
	in := semanticFixtureIntent(t, s, "first-page correction intent")
	alpha, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "shared alpha first", Summary: "alpha body"})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "shared beta second", Summary: "beta body"})
	if err != nil {
		t.Fatal(err)
	}
	gamma, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "shared gamma third", Summary: "gamma body"})
	if err != nil {
		t.Fatal(err)
	}
	indexSemanticFixtureAll(t, s, e)

	q := FactQuery{Session: true, Q: "shared", Mode: "semantic", Limit: 1}
	first, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Facts) != 1 || first.Facts[0].ID != beta.ID || first.Total != 3 || !first.HasMore {
		t.Fatalf("first page = %+v, want beta first of 3", first)
	}
	if _, err := s.UpdateFact(beta.ID, func(f *model.Fact) { f.Summary = "beta revised after page 1" }); err != nil {
		t.Fatal(err)
	}

	q.Cursor = first.NextCursor
	second, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("second page after revising page-1 row: %v", err)
	}
	if len(second.Facts) != 1 || second.Facts[0].ID != gamma.ID || second.Total != 3 || !second.HasMore {
		t.Fatalf("second page = %+v, want gamma at its frozen position with total 3", second)
	}
	if second.Facts[0].Withheld != nil || second.Facts[0].Title != "shared gamma third" {
		t.Fatalf("next unchanged row was masked: %+v", second.Facts[0])
	}
	if second.Search == nil || !second.Search.Complete || second.Search.Indexed != 3 || second.Search.Total != 3 {
		t.Fatalf("second search status = %+v", second.Search)
	}

	q.Cursor = second.NextCursor
	third, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("third page: %v", err)
	}
	if len(third.Facts) != 1 || third.Facts[0].ID != alpha.ID || third.Total != 3 || third.HasMore {
		t.Fatalf("third page = %+v, want alpha last with total 3", third)
	}
}

// TestSessionSemanticTitleEditKeepsCursorOnSnapshotVector reproduces the old
// failure mode: a title-only edit (claim version and hash unchanged) after page
// 1 must not make page 2 look for a vector that the cursor's frozen vector
// watermark cannot see. The page continues from the snapshot text, and the
// visible row is then projected from the live ledger (new title, not withheld).
func TestSessionSemanticTitleEditKeepsCursorOnSnapshotVector(t *testing.T) {
	s := ledger(t)
	e := sessionSemanticEmbedder{}
	in := semanticFixtureIntent(t, s, "title intent")
	alpha, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared alpha old-alpha-title",
		Summary: "alpha body",
	})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared beta old-beta-title",
		Summary: "beta body",
	})
	if err != nil {
		t.Fatal(err)
	}
	indexSemanticFixtureAll(t, s, e)

	q := FactQuery{Session: true, Q: "shared", Mode: "semantic", Limit: 1}
	first, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first.Facts) != 1 || first.Facts[0].ID != beta.ID || first.Total != 2 || !first.HasMore {
		t.Fatalf("first page = %+v, want beta first of 2", first)
	}

	// Both a page-1 row and the next-page row get a display-only title edit.
	if _, err := s.UpdateFact(beta.ID, func(f *model.Fact) { f.Title = "shared beta new-beta-title" }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(alpha.ID, func(f *model.Fact) { f.Title = "shared alpha new-alpha-title" }); err != nil {
		t.Fatal(err)
	}

	q.Cursor = first.NextCursor
	second, err := SemanticFacts(context.Background(), s, q, e)
	if err != nil {
		t.Fatalf("page 2 after title-only edit must not fail with index incomplete: %v", err)
	}
	if len(second.Facts) != 1 || second.Facts[0].ID != alpha.ID || second.Total != 2 || second.HasMore {
		t.Fatalf("second page = %+v, want alpha last with total 2", second)
	}
	row := second.Facts[0]
	if row.Withheld != nil {
		t.Fatalf("title-only edit must not withhold the row: %+v", row)
	}
	if row.Title != "shared alpha new-alpha-title" {
		t.Fatalf("live projection title = %q, want the edited title", row.Title)
	}
	if second.Search == nil || !second.Search.Complete || second.Search.Indexed != 2 || second.Search.Total != 2 {
		t.Fatalf("second search status = %+v", second.Search)
	}
	if _, ok := second.Matches[alpha.ID]; !ok {
		t.Fatalf("visible row lost its match metadata: %+v", second.Matches)
	}

	// The cursor's hit set is still based on the snapshot text, not the edit.
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "old-alpha-title") || strings.Contains(string(raw), "old-beta-title") {
		t.Fatalf("snapshot old title leaked into the output: %s", raw)
	}
}

// TestSemanticSearchRejectsSortAndOrder makes the unsupported axes explicit:
// semantic/hybrid ranking cannot honor severity sort or oldest-first order, so
// the request is rejected with the same 400-class error the lexical path uses
// for an unknown sort instead of silently ignoring it.
func TestSemanticSearchRejectsSortAndOrder(t *testing.T) {
	s := ledger(t)
	e := sessionSemanticEmbedder{}
	in := semanticFixtureIntent(t, s, "sort intent")
	alpha, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "shared alpha"})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "shared beta"})
	if err != nil {
		t.Fatal(err)
	}
	indexSemanticFixtureAll(t, s, e)

	for _, mode := range []string{"semantic", "hybrid"} {
		for _, tc := range []struct {
			name      string
			sort      string
			ascending bool
		}{
			{"sort=severity", "severity", false},
			{"sort=bogus", "bogus", false},
			{"order=oldest", "", true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				_, err := SemanticFacts(context.Background(), s, FactQuery{
					Q: "shared", Mode: mode, Sort: tc.sort, Ascending: tc.ascending, Limit: 10,
				}, e)
				if err == nil {
					t.Fatalf("mode=%s %s was silently accepted", mode, tc.name)
				}
				if !strings.Contains(err.Error(), "not supported") || !strings.Contains(err.Error(), mode) {
					t.Fatalf("error = %v, want an explicit unsupported message naming mode=%s", err, mode)
				}
			})
		}

		t.Run(mode+"/default order and echo", func(t *testing.T) {
			page, err := SemanticFacts(context.Background(), s, FactQuery{
				Q: "shared", Mode: mode, Limit: 10,
			}, e)
			if err != nil {
				t.Fatalf("default %s read: %v", mode, err)
			}
			if page.Search == nil || page.Search.Mode != mode || page.Search.Query == nil ||
				page.Search.Query.Order != mode+"_rank" {
				t.Fatalf("%s search status = %+v", mode, page.Search)
			}
			if page.Query == nil || page.Query.Mode != mode || page.Query.Order != mode+"_rank" ||
				page.Query.Sort != "" || page.Query.Q != "shared" {
				t.Fatalf("%s query echo = %+v", mode, page.Query)
			}
			if mode == "semantic" && (len(page.Facts) != 2 || page.Facts[0].ID != beta.ID || page.Facts[1].ID != alpha.ID) {
				t.Fatalf("semantic similarity order = %+v, want beta then alpha", page.Facts)
			}
		})
	}
}

// TestLexicalFactsEchoAndLegalOrdering keeps the lexical contract intact after
// the semantic change: sort=severity and order=oldest still work, an unknown
// sort still errors, and every effective filter is echoed on the page.
func TestLexicalFactsEchoAndLegalOrdering(t *testing.T) {
	s := ledger(t)
	in := semanticFixtureIntent(t, s, "lexical intent")
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	low, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared low", Severity: "low",
		Tags: []string{"keep"}, CreatedAt: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	high, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "note", Title: "shared high", Severity: "critical",
		Tags: []string{"keep"}, CreatedAt: base.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	sorted, err := Facts(s, FactQuery{Session: true, Q: "shared", Sort: "severity", Limit: 50})
	if err != nil {
		t.Fatalf("sort=severity: %v", err)
	}
	if len(sorted.Facts) != 2 || sorted.Facts[0].ID != high.ID || sorted.Total != 2 {
		t.Fatalf("sort=severity page = %+v, want critical first", sorted)
	}
	if sorted.Query == nil || sorted.Query.Mode != "lexical" || sorted.Query.Sort != "severity" ||
		sorted.Query.Order != "newest" || sorted.Query.Q != "shared" {
		t.Fatalf("sort=severity query echo = %+v", sorted.Query)
	}

	oldest, err := Facts(s, FactQuery{Session: true, Q: "shared", Ascending: true, Limit: 50})
	if err != nil {
		t.Fatalf("order=oldest: %v", err)
	}
	if len(oldest.Facts) != 2 || oldest.Facts[0].ID != low.ID {
		t.Fatalf("order=oldest page = %+v, want oldest first", oldest)
	}
	if oldest.Query == nil || oldest.Query.Order != "oldest" || oldest.Query.Sort != "" {
		t.Fatalf("order=oldest query echo = %+v", oldest.Query)
	}

	filtered, err := Facts(s, FactQuery{
		Session: true, Q: "shared", Kind: "note", Intent: in.ID,
		Status: FactStatusActive, Tag: "keep", Limit: 50,
	})
	if err != nil {
		t.Fatalf("filtered lexical page: %v", err)
	}
	got := filtered.Query
	if got == nil || got.Q != "shared" || got.Kind != "note" || got.Intent != in.ID ||
		got.Status != FactStatusActive || got.Tag != "keep" || got.Mode != "lexical" ||
		got.Sort != "" || got.Order != "newest" {
		t.Fatalf("filtered query echo = %+v", got)
	}

	if _, err := Facts(s, FactQuery{Session: true, Q: "shared", Sort: "bogus", Limit: 50}); err == nil {
		t.Fatal("unknown lexical sort was silently accepted")
	}
}
