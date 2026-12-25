package retrieval

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func ledger(t *testing.T) *store.Store {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestSessionFactCursorMasksWithdrawnAndRevisedRowsInPlace(t *testing.T) {
	s := ledger(t)
	var facts []model.Fact
	for _, title := range []string{"first fixture", "second fixture", "third fixture"} {
		f, err := s.AddFact(model.Fact{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		facts = append(facts, f)
	}
	q := FactQuery{Session: true, Ascending: true, Limit: 1}
	first, err := Facts(s, q)
	if err != nil || len(first.Facts) != 1 || first.Facts[0].ID != facts[0].ID || first.NextCursor == "" {
		t.Fatalf("first page = %+v (%v)", first, err)
	}
	if first.Facts[0].Withdrawn() {
		t.Fatalf("active row was projected as withdrawn: %+v", first.Facts[0])
	}
	if _, err := s.WithdrawFact(facts[1].ID, "test", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(facts[2].ID, func(f *model.Fact) { f.Summary = "revised after the snapshot" }); err != nil {
		t.Fatal(err)
	}
	q.Cursor = first.NextCursor
	second, err := Facts(s, q)
	if err != nil || len(second.Facts) != 1 || second.Facts[0].ID != facts[1].ID {
		t.Fatalf("second page = %+v (%v)", second, err)
	}
	if got := second.Facts[0]; got.Title != "" || !got.Withdrawn() {
		t.Fatalf("withdrawn row was not masked as an identity placeholder: %+v", got)
	}
	q.Cursor = second.NextCursor
	third, err := Facts(s, q)
	if err != nil || len(third.Facts) != 1 || third.Facts[0].ID != facts[2].ID {
		t.Fatalf("third page = %+v (%v)", third, err)
	}
	if got := third.Facts[0]; got.Title != "" || got.Summary != "" || got.ClaimVersion != 0 {
		t.Fatalf("re-stated row was not masked as an identity placeholder: %+v", got)
	}
}

func TestFactStatusFilterSelectsActiveAndWithdrawn(t *testing.T) {
	s := ledger(t)
	keep, err := s.AddFact(model.Fact{Kind: "vuln", Title: "active finding"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.AddFact(model.Fact{Kind: "vuln", Title: "withdrawn finding"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(gone.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}

	withdrawn, err := Facts(s, FactQuery{Status: FactStatusWithdrawn, Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(withdrawn.Facts) != 1 || withdrawn.Facts[0].ID != gone.ID || !withdrawn.Facts[0].Withdrawn() {
		t.Fatalf("status=withdrawn page = %+v", withdrawn.Facts)
	}

	active, err := Facts(s, FactQuery{Status: FactStatusActive, Ascending: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(active.Facts) != 1 || active.Facts[0].ID != keep.ID || active.Facts[0].Withdrawn() {
		t.Fatalf("status=active page = %+v", active.Facts)
	}

	for _, bad := range []string{"verified", "unverified", "rejected"} {
		if _, err := Facts(s, FactQuery{Status: bad}); err == nil || !strings.Contains(err.Error(), "unknown status") {
			t.Fatalf("status=%q = %v, want the unknown-status error", bad, err)
		}
	}
}
func TestFactPagesKeepSnapshotAndAllFilters(t *testing.T) {
	s := ledger(t)
	a, _ := s.CreateIntent(model.Intent{Title: "a"})
	b, _ := s.CreateIntent(model.Intent{Title: "b"})
	ids := map[string]bool{}
	for i := 0; i < 7; i++ {
		f, e := s.AddFact(model.Fact{IntentID: a.ID, Kind: "note", Title: fmt.Sprintf("old %02d", i), Summary: "shared remote", Doc: "historical credential", Tags: []string{"context:x"}})
		if e != nil {
			t.Fatal(e)
		}
		ids[f.ID] = true
	}
	_, _ = s.AddFact(model.Fact{IntentID: b.ID, Kind: "note", Title: "shared remote", Doc: "credential"})
	q := FactQuery{Q: "shared credential", Kind: "note", Intent: a.ID, Tag: "context:x", Limit: 2, Ascending: true}
	page, e := Facts(s, q)
	if e != nil || len(page.Facts) != 2 || page.Total != 7 {
		t.Fatalf("%+v %v", page, e)
	}
	seen := map[string]bool{}
	for _, f := range page.Facts {
		seen[f.ID] = true
	}
	for _, f := range s.ListFacts(a.ID, 0) {
		_, e = s.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "changed"; f.Doc = "changed" })
		if e != nil {
			t.Fatal(e)
		}
	}
	_, _ = s.AddFact(model.Fact{IntentID: a.ID, Kind: "note", Title: "shared credential"})
	for page.HasMore {
		q.Cursor = page.NextCursor
		page, e = Facts(s, q)
		if e != nil {
			t.Fatal(e)
		}
		for _, f := range page.Facts {
			if seen[f.ID] || f.Doc != "historical credential" {
				t.Fatalf("moving snapshot: %+v", f)
			}
			seen[f.ID] = true
		}
	}
	if len(seen) != 7 {
		t.Fatalf("lost history: %d", len(seen))
	}
	q.Intent = b.ID
	q.Cursor = encode(cursor{Version: page.Version, Query: "wrong"})
	if _, e = Facts(s, q); e == nil {
		t.Fatal("changed query accepted")
	}
}
func TestUnacknowledgedContextReplaysAcrossRestart(t *testing.T) {
	s := ledger(t)
	for i := 0; i < 24; i++ {
		_, e := s.AddFact(model.Fact{Title: fmt.Sprintf("fact %d", i)})
		if e != nil {
			t.Fatal(e)
		}
	}
	first, e := WorkingContext(s, "commander")
	if e != nil {
		t.Fatal(e)
	}
	if !first.Changes.HasMore || !first.Survey.HasMore {
		t.Fatal("fixture did not paginate")
	}
	s, e = store.Open(s.Path())
	if e != nil {
		t.Fatal(e)
	}
	_, _ = s.AddFact(model.Fact{Title: "new after delivery"})
	again, e := WorkingContext(s, "commander")
	if e != nil || again.DeliveryID != first.DeliveryID || again.Changes.NextCursor != first.Changes.NextCursor {
		t.Fatalf("delivery moved: %v", e)
	}
	if e = s.AcknowledgeDelivery("commander", first.DeliveryID); e != nil {
		t.Fatal(e)
	}
	next, e := WorkingContext(s, "commander")
	if e != nil {
		t.Fatal(e)
	}
	if next.DeliveryID == first.DeliveryID || next.Survey.Facts[0].ID == first.Survey.Facts[0].ID {
		t.Fatal("survey starved behind newest changes")
	}
	if e = s.AcknowledgeDelivery("commander", first.DeliveryID); e == nil {
		t.Fatal("stale acknowledgement advanced cursor")
	}
}
func TestGraphRetainsAllPremisesAndReportsPageBoundaries(t *testing.T) {
	s := ledger(t)
	refs := []string{}
	for i := 0; i < 17; i++ {
		f, _ := s.AddFact(model.Fact{Title: fmt.Sprintf("premise %d", i)})
		refs = append(refs, f.ID)
	}
	in, _ := s.CreateIntent(model.Intent{Title: "joint premise", FromFactIDs: refs})
	q := GraphQuery{Roots: []string{"intent:" + in.ID}, Direction: "ancestors", Depth: 0, Limit: 3}
	seen := map[string]bool{}
	boundaries := 0
	for {
		p, e := Graph(s, q)
		if e != nil {
			t.Fatal(e)
		}
		for _, f := range p.Facts {
			seen[f.ID] = true
		}
		for _, i := range p.Intents {
			if len(i.FromFactIDs) != 17 {
				t.Fatal("premises clipped")
			}
		}
		boundaries += len(p.Boundary)
		if !p.HasMore {
			break
		}
		q.Cursor = p.NextCursor
	}
	if len(seen) != 17 || boundaries == 0 {
		t.Fatalf("facts=%d boundary=%d", len(seen), boundaries)
	}
}
func TestChangesFinishFixedBatchBeforeNewerWrites(t *testing.T) {
	s := ledger(t)
	for i := 0; i < 5; i++ {
		_, _ = s.AddFact(model.Fact{Title: fmt.Sprint(i)})
	}
	p, e := Changes(s, "", 2, 0)
	if e != nil {
		t.Fatal(e)
	}
	watermark := p.HighWatermark
	_, _ = s.AddFact(model.Fact{Title: "later"})
	for p.HasMore {
		p, e = Changes(s, p.NextCursor, 2, 0)
		if e != nil {
			t.Fatal(e)
		}
		if p.HighWatermark != watermark {
			t.Fatal("new writes moved the batch")
		}
	}
	p, e = Changes(s, p.NextCursor, 2, 0)
	if e != nil || len(p.Changes) != 1 {
		t.Fatalf("later changes lost: %+v %v", p, e)
	}
}

func TestChangesSinceSnapshotCountsOnlyContent(t *testing.T) {
	s := ledger(t)
	if _, e := s.AddFact(model.Fact{Kind: "note", Title: "first"}); e != nil {
		t.Fatal(e)
	}
	p, e := Changes(s, "", 50, 0)
	if e != nil {
		t.Fatal(e)
	}
	snapshot := p.HighWatermark
	if _, e = s.AddRun(model.Run{IntentID: "in_x"}); e != nil {
		t.Fatal(e)
	}
	if live := s.Watermark(); live.Seq <= snapshot.Seq {
		t.Fatalf("run bookkeeping did not advance the durable seq: %+v", live)
	}
	p, e = Changes(s, "", 50, snapshot.Seq)
	if e != nil {
		t.Fatal(e)
	}
	if p.Pending != 0 || len(p.Changes) != 0 {
		t.Fatalf("bookkeeping-only write reported content changes: %+v", p)
	}
	if _, e = s.AddFact(model.Fact{Kind: "note", Title: "second"}); e != nil {
		t.Fatal(e)
	}
	p, e = Changes(s, "", 50, snapshot.Seq)
	if e != nil {
		t.Fatal(e)
	}
	if p.Pending != 1 || len(p.Changes) != 1 {
		t.Fatalf("content write not reported since snapshot: %+v", p)
	}
	if p.HighWatermark.Seq <= snapshot.Seq {
		t.Fatalf("high watermark did not advance: %+v", p.HighWatermark)
	}
	if future, e := Changes(s, "", 50, p.HighWatermark.Seq+50); e != nil {
		t.Fatal(e)
	} else if len(future.Changes) != 0 || future.Pending != 0 || future.HasMore {
		t.Fatalf("a since watermark beyond live must not replay history: %+v", future)
	}
}

func TestChangesFutureSinceDoesNotReplayAnotherLedgersBaseline(t *testing.T) {
	older := ledger(t)
	for i := 0; i < 5; i++ {
		if _, err := older.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("old %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	oldWatermark := older.Watermark()
	oldToken := ""
	if page, err := Changes(older, "", 1, 0); err != nil || page.NextCursor == "" {
		t.Fatalf("old ledger cursor: %+v %v", page, err)
	} else {
		oldToken = page.NextCursor
	}

	replacement := ledger(t)
	for i := 0; i < 2; i++ {
		if _, err := replacement.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("new %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if replacement.Watermark().Seq >= oldWatermark.Seq {
		t.Fatalf("fixture watermarks did not regress: old=%+v new=%+v", oldWatermark, replacement.Watermark())
	}
	if _, err := Changes(replacement, oldToken, 50, 0); err == nil || !strings.Contains(err.Error(), "cursor_expired") {
		t.Fatalf("cross-epoch cursor error = %v, want cursor_expired", err)
	}
	if page, err := Changes(replacement, "", 50, oldWatermark.Seq); err != nil {
		t.Fatal(err)
	} else if len(page.Changes) != 0 || page.Pending != 0 || page.HasMore {
		t.Fatalf("foreign/future since replayed the replacement ledger: %+v", page)
	}
}

func TestFactsSortBySeverityIsServerSide(t *testing.T) {
	s := ledger(t)
	in, _ := s.CreateIntent(model.Intent{Title: "vulns"})
	for _, sev := range []string{"", model.SeverityLow, model.SeverityCritical, model.SeverityMedium, model.SeverityHigh} {
		if _, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "vuln", Title: "f-" + sev, Severity: sev}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := Facts(s, FactQuery{Kind: "vuln", Sort: "severity", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{model.SeverityCritical, model.SeverityHigh, model.SeverityMedium, model.SeverityLow, ""}
	if len(page.Facts) != len(want) {
		t.Fatalf("rows = %d", len(page.Facts))
	}
	for i, sev := range want {
		if page.Facts[i].Severity != sev {
			t.Fatalf("row %d severity = %q, want %q", i, page.Facts[i].Severity, sev)
		}
	}
	if _, err := Facts(s, FactQuery{Sort: "cvss"}); err == nil {
		t.Fatal("an unknown sort must be refused, not silently ignored")
	}
}

func TestFactsRetainsIDMatchesOutsideFullTextIndex(t *testing.T) {
	s := ledger(t)
	f, err := s.AddFact(model.Fact{ID: "f_fixture_identifier", Title: "plain text", Tags: []string{"original"}})
	if err != nil {
		t.Fatal(err)
	}
	query := FactQuery{Q: f.ID + " plain"}
	page, err := Facts(s, query)
	if err != nil || len(page.Facts) != 1 || page.Facts[0].ID != f.ID {
		t.Fatalf("ID search: %+v, %v", page, err)
	}
	page.Facts[0].Tags[0] = "modified"
	page, err = Facts(s, query)
	if err != nil || len(page.Facts) != 1 || len(page.Facts[0].Tags) != 1 || page.Facts[0].Tags[0] != "original" {
		t.Fatalf("caller modified the ledger: %+v, %v", page, err)
	}
}
