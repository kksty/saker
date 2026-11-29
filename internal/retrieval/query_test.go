package retrieval

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestLedgerOrdersIntentsBeforeFormattingTimestamps(t *testing.T) {
	second := time.Date(2026, time.November, 29, 10, 0, 0, 0, time.UTC)
	older := model.Intent{ID: "a", UpdatedAt: second.Add(time.Millisecond)}
	newer := model.Intent{ID: "z", UpdatedAt: second.Add(2 * time.Millisecond)}
	// Both timestamps render as the same second. Sorting their display strings
	// allowed the older intent to win by ID, even at the limit boundary.
	if !newerIntentFirst(newer, older) || newerIntentFirst(older, newer) {
		t.Fatal("ledger did not order same-second updates by actual timestamp")
	}
	newer.UpdatedAt = older.UpdatedAt.In(time.FixedZone("UTC+8", 8*60*60))
	if !newerIntentFirst(older, newer) {
		t.Fatal("equal instants must use ID as the tie breaker")
	}
}

func ledger(t *testing.T) *store.Store {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestSessionFactCursorMasksWithdrawnRowInPlace(t *testing.T) {
	s := ledger(t)
	var facts []model.Fact
	for _, title := range []string{"first fixture", "second fixture"} {
		f, err := s.AddFact(model.Fact{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass"}); err != nil {
			t.Fatal(err)
		}
		facts = append(facts, f)
	}
	q := FactQuery{Session: true, Ascending: true, Limit: 1}
	first, err := Facts(s, q)
	if err != nil || len(first.Facts) != 1 || first.Facts[0].ID != facts[0].ID || first.NextCursor == "" {
		t.Fatalf("first page = %+v (%v)", first, err)
	}
	if _, err := s.WithdrawFact(facts[1].ID, "test", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	q.Cursor = first.NextCursor
	second, err := Facts(s, q)
	if err != nil || len(second.Facts) != 1 || second.Facts[0].ID != facts[1].ID || second.Facts[0].Title != "" || second.Facts[0].Status != "withdrawn" {
		t.Fatalf("second page = %+v (%v)", second, err)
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

// The console keeps one graph snapshot and asks "did any ledger *content*
// change after this seq?" using ?since=. Run/message bookkeeping advances the
// durable seq without a versions row, so a raw watermark comparison would reload
// the whole graph for writes that never touched a node.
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
	// A caller with a snapshot from ahead of this ledger (reset epoch) gets the
	// current window, not an error: the epoch mismatch itself is the signal.
	if _, e = Changes(s, "", 50, p.HighWatermark.Seq+50); e != nil {
		t.Fatal(e)
	}
}

// Severity order is a server decision: the console passes the param and never
// sorts on its own, and an ungraded row sorts below every graded one.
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

// Fact IDs are lexical matches even though SQLite indexes title, summary and
// document text. Pruning before copying must retain ID matches and return
// detached rows for callers that decorate or mask the page.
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
