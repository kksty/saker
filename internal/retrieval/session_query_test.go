package retrieval

import (
	"fmt"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A session query must match the frozen snapshot's original row before the
// visibility projection masks it. Regression: Facts used to run the query over
// the already-projected rows, whose Title/Summary/Doc/Tags had been cleared for
// a withdrawn row. A keyword that only existed on that withdrawn row therefore
// returned total=0 with no withheld row, making "no match" indistinguishable
// from "the only match is withheld".
//
// Boundary: matching uses old title/summary/doc (and tags in the tag test);
// status is part of the frozen snapshot filter (a row that changes state after
// a cursor does not leave the match set), while the returned row is still an
// identity-only placeholder carrying current visibility — never the old content.
func TestSessionQueryMatchesWithdrawnSnapshotTextAsWithheldRow(t *testing.T) {
	s := ledger(t)
	withdrawn, err := s.AddFact(model.Fact{
		Kind:    "vuln",
		Title:   "legacy login bypass",
		Summary: "stale summary marker",
		Doc:     "obsolete body marker",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(withdrawn.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		q    string
		want int
	}{
		{"old title", "legacy", 1},
		{"old summary", "stale", 1},
		{"old doc", "obsolete", 1},
		{"no match", "nonexistent-term", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := Facts(s, FactQuery{Session: true, Q: tc.q, Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			if page.Total != tc.want || len(page.Facts) != tc.want {
				t.Fatalf("q=%q: total=%d rows=%d, want %d; page=%+v", tc.q, page.Total, len(page.Facts), tc.want, page)
			}
			if tc.want == 0 {
				return
			}
			got := page.Facts[0]
			if got.ID != withdrawn.ID {
				t.Fatalf("q=%q: returned %q, want withheld row %q", tc.q, got.ID, withdrawn.ID)
			}
			if got.Title != "" || got.Summary != "" || got.Doc != "" {
				t.Fatalf("q=%q: withheld row leaked old content: %+v", tc.q, got)
			}
			if got.Withheld == nil || got.Withheld.Reason != model.WithheldWithdrawn {
				t.Fatalf("q=%q: withheld = %+v, want reason %q", tc.q, got.Withheld, model.WithheldWithdrawn)
			}
			if !got.Withdrawn() {
				t.Fatalf("q=%q: withdrawn state lost: %+v", tc.q, got)
			}
		})
	}

	// A fresh query's snapshot already sees the withdrawal, so active excludes it.
	// Status is not matching current visibility at each page: below, a row that
	// changes after the cursor must stay in its frozen match position.
	active, err := Facts(s, FactQuery{Session: true, Q: "legacy", Status: FactStatusActive, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if active.Total != 0 || len(active.Facts) != 0 {
		t.Fatalf("status=active returned a withdrawn row: %+v", active)
	}
	onlyWithdrawn, err := Facts(s, FactQuery{Session: true, Q: "legacy", Status: FactStatusWithdrawn, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if onlyWithdrawn.Total != 1 || len(onlyWithdrawn.Facts) != 1 || !onlyWithdrawn.Facts[0].Withdrawn() {
		t.Fatalf("status=withdrawn page = %+v", onlyWithdrawn)
	}
}

// A state change after a cursor must not shrink the active-status match set and
// skip a still-active row. The first page freezes two active matches; hiding the
// first row later must not make the second page return empty.
func TestSessionQueryPaginationKeepsFrozenStatusMatches(t *testing.T) {
	s := ledger(t)
	var facts []model.Fact
	for _, title := range []string{"shared 0", "shared 1"} {
		f, err := s.AddFact(model.Fact{Kind: "note", Title: title, Summary: "shared"})
		if err != nil {
			t.Fatal(err)
		}
		facts = append(facts, f)
	}
	q := FactQuery{Session: true, Q: "shared", Status: FactStatusActive, Ascending: true, Limit: 1}
	first, err := Facts(s, q)
	if err != nil || len(first.Facts) != 1 || first.Facts[0].ID != facts[0].ID || first.Total != 2 || !first.HasMore {
		t.Fatalf("first page = %+v (%v)", first, err)
	}
	if _, err := s.WithdrawFact(facts[0].ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}
	q.Cursor = first.NextCursor
	second, err := Facts(s, q)
	if err != nil || len(second.Facts) != 1 || second.Facts[0].ID != facts[1].ID ||
		second.Total != 2 || second.HasMore {
		t.Fatalf("second page = %+v (%v); active row was skipped or the cursor snapshot moved", second, err)
	}
}

// A withdrawal or correction between pages must not change the snapshot match
// set. The old code masked rows before matching, so mutating the first of two
// matching rows shrank the matched set to one; the old cursor offset then
// pointed past the end and skipped the still-active second match (or dropped the
// masked match from total). The match set, total and page slots must stay pinned
// to the cursor's frozen snapshot while only each returned row is projected.
func TestSessionQueryPaginationKeepsFrozenMatchPositionsAcrossMasking(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mutate       func(t *testing.T, s *store.Store, facts *[2]model.Fact)
		wantWithheld string // "" means the second-page row must stay readable
	}{
		{
			name: "withdraw first match leaves the active second match in place",
			mutate: func(t *testing.T, s *store.Store, facts *[2]model.Fact) {
				if _, err := s.WithdrawFact(facts[0].ID, "operator", "", "fixture 撤回"); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "withdraw second match keeps its page slot as withheld",
			mutate: func(t *testing.T, s *store.Store, facts *[2]model.Fact) {
				if _, err := s.WithdrawFact(facts[1].ID, "operator", "", "fixture 撤回"); err != nil {
					t.Fatal(err)
				}
			},
			wantWithheld: model.WithheldWithdrawn,
		},
		{
			name: "revise second match keeps its page slot as withheld",
			mutate: func(t *testing.T, s *store.Store, facts *[2]model.Fact) {
				if _, err := s.UpdateFact(facts[1].ID, func(f *model.Fact) { f.Summary = "revised after the snapshot" }); err != nil {
					t.Fatal(err)
				}
			},
			wantWithheld: model.WithheldAssertionChanged,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ledger(t)
			base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			var facts [2]model.Fact
			for i := range facts {
				f, err := s.AddFact(model.Fact{
					Kind:      "note",
					Title:     fmt.Sprintf("shared marker %d", i),
					CreatedAt: base.Add(time.Duration(i) * time.Minute),
				})
				if err != nil {
					t.Fatal(err)
				}
				facts[i] = f
			}

			q := FactQuery{Session: true, Q: "shared", Ascending: true, Limit: 1}
			first, err := Facts(s, q)
			if err != nil {
				t.Fatal(err)
			}
			if first.Total != 2 || len(first.Facts) != 1 || first.Facts[0].ID != facts[0].ID || !first.HasMore || first.NextCursor == "" {
				t.Fatalf("first page = %+v", first)
			}

			tc.mutate(t, s, &facts)

			q.Cursor = first.NextCursor
			second, err := Facts(s, q)
			if err != nil {
				t.Fatal(err)
			}
			if second.Total != 2 {
				t.Fatalf("second page total = %d, want 2 (masked match still counts)", second.Total)
			}
			if len(second.Facts) != 1 || second.Facts[0].ID != facts[1].ID {
				t.Fatalf("second page = %+v, want row %q at the old offset", second.Facts, facts[1].ID)
			}
			if second.HasMore || second.NextCursor != "" {
				t.Fatalf("second page should be the last page: %+v", second)
			}
			got := second.Facts[0]
			if tc.wantWithheld == "" {
				if got.Withdrawn() || got.Withheld != nil || got.Title == "" {
					t.Fatalf("active second match was masked: %+v", got)
				}
			} else {
				if got.Withheld == nil || got.Withheld.Reason != tc.wantWithheld || got.Title != "" || got.Summary != "" {
					t.Fatalf("second match was not a %q withheld placeholder: %+v", tc.wantWithheld, got)
				}
				if got.Withdrawn() != (tc.wantWithheld == model.WithheldWithdrawn) {
					t.Fatalf("withdrawn state = %v for reason %q: %+v", got.Withdrawn(), tc.wantWithheld, got)
				}
			}
		})
	}
}

// A tag filter runs on the frozen row too: a tag that exists only on a masked
// row must still find it (and return it withheld), rather than dropping it from
// total because the placeholder no longer carries tags.
func TestSessionQueryTagUsesMaskedRowsOriginalTags(t *testing.T) {
	s := ledger(t)
	masked, err := s.AddFact(model.Fact{Kind: "note", Title: "tagged row", Tags: []string{"product:legacy"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFact(model.Fact{Kind: "note", Title: "untagged row"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(masked.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}

	page, err := Facts(s, FactQuery{Session: true, Tag: "product:legacy", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Facts) != 1 || page.Facts[0].ID != masked.ID {
		t.Fatalf("tag page = %+v, want only withheld row %q", page, masked.ID)
	}
	got := page.Facts[0]
	if got.Withheld == nil || got.Withheld.Reason != model.WithheldWithdrawn || got.Title != "" || len(got.Tags) != 0 {
		t.Fatalf("tag-matched withheld row = %+v", got)
	}
}
