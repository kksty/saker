package retrieval

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// changeRow returns the change row for one record and operation. A missing row
// fails the test: the delivery must never drop or reorder a change.
func changeRow(t *testing.T, ctx Context, id, operation string) *DeliveryChange {
	t.Helper()
	for i := range ctx.Changes.Changes {
		c := &ctx.Changes.Changes[i]
		if c.ID == id && c.Operation == operation {
			return c
		}
	}
	t.Fatalf("delivery has no %s change for %s: %+v", operation, id, ctx.Changes.Changes)
	return nil
}

// The survey is a summary layer too, so its rows must report an actual cut and
// only an actual cut: exactly 240 runes fit, 241 is clipped, a short summary
// whose author ended it with "…" is not clipped, and a normal empty summary is
// a real value (not withheld) that was never truncated. Failure makes a
// truncated survey text indistinguishable from a complete one, or marks a
// complete/empty value as cut. The delivery identity and pagination must not
// change when the same pending page is read again.
func TestSurveySummaryTruncationFlagBoundary(t *testing.T) {
	s := ledger(t)
	authored := "仅适用于第一版…"
	exact := strings.Repeat("文", 240)
	over := strings.Repeat("文", 241)
	authoredFact, err := s.AddFact(model.Fact{Kind: "host", Title: "doc-authored", Summary: authored})
	if err != nil {
		t.Fatal(err)
	}
	exactFact, err := s.AddFact(model.Fact{Kind: "host", Title: "doc-exact", Summary: exact})
	if err != nil {
		t.Fatal(err)
	}
	overFact, err := s.AddFact(model.Fact{Kind: "host", Title: "doc-over", Summary: over})
	if err != nil {
		t.Fatal(err)
	}
	emptyFact, err := s.AddFact(model.Fact{Kind: "host", Title: "doc-empty"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name      string
		id        string
		summary   string
		truncated bool
	}{
		{"authored-ellipsis-short", authoredFact.ID, authored, false},
		{"exactly-240", exactFact.ID, exact, false},
		{"241-clipped", overFact.ID, strings.Repeat("文", 240) + "…", true},
		{"normal-empty", emptyFact.ID, "", false},
	}
	check := func(t *testing.T, ctx Context) {
		t.Helper()
		for _, tc := range want {
			got := findFact(ctx.Survey.Facts, tc.id)
			if got == nil {
				t.Fatalf("%s missing from survey: %+v", tc.name, ctx.Survey.Facts)
			}
			if got.Withheld != nil {
				t.Fatalf("%s projected as withheld: %+v", tc.name, got)
			}
			if got.Summary != tc.summary || got.SummaryTruncated != tc.truncated {
				t.Fatalf("%s summary=%q truncated=%v, want %q/%v",
					tc.name, got.Summary, got.SummaryTruncated, tc.summary, tc.truncated)
			}
		}
		// The flag has to survive JSON marshaling to reach the reader; the
		// normal empty summary stays a visible empty value, not a withheld row.
		rawOver, err := json.Marshal(findFact(ctx.Survey.Facts, overFact.ID))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(rawOver), `"summary_truncated":true`) {
			t.Fatalf("clipped survey row lacks the flag: %s", rawOver)
		}
		rawExact, _ := json.Marshal(findFact(ctx.Survey.Facts, exactFact.ID))
		if strings.Contains(string(rawExact), `"summary_truncated":true`) {
			t.Fatalf("exact-budget survey row claimed truncation: %s", rawExact)
		}
		rawEmpty, _ := json.Marshal(findFact(ctx.Survey.Facts, emptyFact.ID))
		if !strings.Contains(string(rawEmpty), `"summary":""`) || strings.Contains(string(rawEmpty), `"withheld"`) ||
			strings.Contains(string(rawEmpty), `"summary_truncated"`) {
			t.Fatalf("normal empty summary was not a visible empty value: %s", rawEmpty)
		}
	}
	check(t, ctx)
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if again.DeliveryID != ctx.DeliveryID || again.Changes.NextCursor != ctx.Changes.NextCursor ||
		again.Changes.HasMore != ctx.Changes.HasMore || again.Changes.Pending != ctx.Changes.Pending {
		t.Fatalf("pending replay moved the delivery: %+v -> %+v", ctx.Changes, again.Changes)
	}
	check(t, again)
}

// A delivery change row for an update must let the reader locate the record and
// read the new value from the same delivery instead of only knowing which
// column changed. The values come from the live snapshot with the record's
// claim version, source and recorded times; replaying the same delivery
// without a change keeps them. Replay after another correction must not
// re-show the old title/summary as current: the row reports
// assertion_changed and clears its snapshot. Delivery id, cursor, page order
// and the create row's identity-only shape stay unchanged.
func TestDeliveryChangeEnrichmentAndReplayHidesStaleContent(t *testing.T) {
	s := ledger(t)
	effective := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	observed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	created, err := s.AddFact(model.Fact{
		Kind: "host", Title: "文档甲", Summary: "旧负责人甲",
		SourceRef: "audit:doc-1", ObservedAt: &observed, EffectiveAt: &effective,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(created.ID, func(f *model.Fact) { f.Summary = "负责人乙" }); err != nil {
		t.Fatal(err)
	}
	live, ok := s.FactByID(created.ID)
	if !ok || live.ClaimVersion != 2 {
		t.Fatalf("fixture live fact = %+v (%v)", live, ok)
	}

	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	// A create row keeps today's minimal shape: no value, no enrichment.
	create := changeRow(t, ctx, created.ID, "create")
	if create.Fields != nil || create.Value != nil || create.ContentState != "" ||
		create.Title != "" || create.Summary != "" || create.SummaryTruncated ||
		create.ClaimVersion != 0 || create.SourceRef != "" ||
		create.EffectiveAt != nil || create.ObservedAt != nil || create.ClaimEnteredAt != nil {
		t.Fatalf("create row gained enrichment: %+v", create)
	}
	update := changeRow(t, ctx, created.ID, "update")
	if update.ContentState != DeliveryContentVisible {
		t.Fatalf("update content_state = %q, want visible", update.ContentState)
	}
	if update.Title != "文档甲" || update.Summary != "负责人乙" || update.SummaryTruncated {
		t.Fatalf("update display values = %q / %q / truncated=%v", update.Title, update.Summary, update.SummaryTruncated)
	}
	if update.ClaimVersion != live.ClaimVersion {
		t.Fatalf("update claim_version = %d, want live %d", update.ClaimVersion, live.ClaimVersion)
	}
	if update.SourceRef != "audit:doc-1" {
		t.Fatalf("update source_ref = %q", update.SourceRef)
	}
	if update.EffectiveAt == nil || !update.EffectiveAt.Equal(effective) ||
		update.ObservedAt == nil || !update.ObservedAt.Equal(observed) {
		t.Fatalf("update times = effective %v observed %v", update.EffectiveAt, update.ObservedAt)
	}
	if update.ClaimEnteredAt == nil || update.ClaimEnteredAt.IsZero() {
		t.Fatalf("update lost claim_entered_at: %+v", update)
	}
	if live.ClaimEnteredAt != nil && !update.ClaimEnteredAt.Equal(*live.ClaimEnteredAt) {
		t.Fatalf("claim_entered_at = %v, want live %v", update.ClaimEnteredAt, live.ClaimEnteredAt)
	}
	if len(update.Fields) == 0 {
		t.Fatal("update lost the field list that says what changed")
	}

	id0, cursor0 := ctx.DeliveryID, ctx.Changes.NextCursor
	hasMore0, pending0 := ctx.Changes.HasMore, ctx.Changes.Pending
	updateJSON, err := json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	// Replaying the same unacknowledged delivery with no ledger change must
	// keep every value and the same identity/pagination.
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if again.DeliveryID != id0 || again.Changes.NextCursor != cursor0 ||
		again.Changes.HasMore != hasMore0 || again.Changes.Pending != pending0 {
		t.Fatalf("unchanged replay moved the delivery: %+v -> %+v", ctx.Changes, again.Changes)
	}
	againUpdate := changeRow(t, again, created.ID, "update")
	againJSON, err := json.Marshal(againUpdate)
	if err != nil {
		t.Fatal(err)
	}
	if string(againJSON) != string(updateJSON) {
		t.Fatalf("unchanged replay changed the row:\n%s\n%s", updateJSON, againJSON)
	}

	// Correct the fact again after the delivery was built. The pending payload
	// still holds the visible snapshot; replay must not show it as current.
	if _, err := s.UpdateFact(created.ID, func(f *model.Fact) { f.Summary = "负责人丙" }); err != nil {
		t.Fatal(err)
	}
	stale, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if stale.DeliveryID != id0 || stale.Changes.NextCursor != cursor0 ||
		stale.Changes.HasMore != hasMore0 || stale.Changes.Pending != pending0 {
		t.Fatalf("stale replay moved the delivery: %+v -> %+v", ctx.Changes, stale.Changes)
	}
	if len(stale.Changes.Changes) != len(ctx.Changes.Changes) {
		t.Fatalf("stale replay changed the row count: %d -> %d", len(ctx.Changes.Changes), len(stale.Changes.Changes))
	}
	for i := range stale.Changes.Changes {
		a, b := ctx.Changes.Changes[i], stale.Changes.Changes[i]
		if a.Seq != b.Seq || a.Kind != b.Kind || a.ID != b.ID || a.Operation != b.Operation {
			t.Fatalf("stale replay reordered row %d: %+v vs %+v", i, a, b)
		}
	}
	staleUpdate := changeRow(t, stale, created.ID, "update")
	if staleUpdate.Seq != update.Seq || staleUpdate.Version != update.Version ||
		!reflect.DeepEqual(staleUpdate.Fields, update.Fields) {
		t.Fatalf("stale replay changed the row's identity/history: %+v vs %+v", staleUpdate, update)
	}
	if staleUpdate.ContentState != DeliveryContentAssertionChanged {
		t.Fatalf("stale update content_state = %q, want assertion_changed", staleUpdate.ContentState)
	}
	if staleUpdate.Title != "" || staleUpdate.Summary != "" || staleUpdate.SummaryTruncated ||
		staleUpdate.ClaimVersion != 0 || staleUpdate.SourceRef != "" ||
		staleUpdate.EffectiveAt != nil || staleUpdate.ObservedAt != nil || staleUpdate.ClaimEnteredAt != nil {
		t.Fatalf("stale update kept snapshot values: %+v", staleUpdate)
	}
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{
		"文档甲", "负责人乙", "audit:doc-1",
		`"claim_version":`, `"effective_at":`, `"observed_at":`, `"claim_entered_at":`,
	} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("stale replay re-exposed %q: %s", gone, raw)
		}
	}
	if !strings.Contains(string(raw), `"content_state":"assertion_changed"`) {
		t.Fatalf("stale replay did not state assertion_changed: %s", raw)
	}
	// The survey row for the same fact is a withheld placeholder, and its
	// custom marshal drops the truncation flag and the old text.
	survey := findFact(stale.Survey.Facts, created.ID)
	if survey == nil || survey.Withheld == nil || survey.Withheld.Reason != model.WithheldAssertionChanged {
		t.Fatalf("survey row = %+v, want a withheld assertion_changed placeholder", survey)
	}
	if survey.SummaryTruncated || survey.Title != "" || survey.Summary != "" {
		t.Fatalf("survey placeholder kept content/flag: %+v", survey)
	}
	rawSurvey, err := json.Marshal(*survey)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSurvey), "summary_truncated") || strings.Contains(string(rawSurvey), "文档甲") {
		t.Fatalf("survey placeholder JSON leaked content/flag: %s", rawSurvey)
	}
	// A second stale read is stable: the state is explicit, not a transient.
	staleAgain, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if row := changeRow(t, staleAgain, created.ID, "update"); row.ContentState != DeliveryContentAssertionChanged ||
		row.Title != "" || row.Summary != "" {
		t.Fatalf("second stale replay changed state: %+v", row)
	}
}

// Withdrawing a fact after a delivery was built must not let the pending
// delivery replay its visible snapshot: the update row stays in place with its
// field list and reports content_state withdrawn with no title, summary, claim
// version, times or source, while the survey row becomes a withheld
// placeholder. Failure leaks retracted content through the unacknowledged
// delivery or moves its id/cursor.
func TestDeliveryReplayHidesWithdrawnFactContent(t *testing.T) {
	s := ledger(t)
	created, err := s.AddFact(model.Fact{Kind: "vuln", Title: "待撤回文档", Summary: "旧结论"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeDelivery("commander", first.DeliveryID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(created.ID, func(f *model.Fact) { f.Summary = "新结论" }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	update := changeRow(t, ctx, created.ID, "update")
	if update.ContentState != DeliveryContentVisible || update.Title != "待撤回文档" || update.Summary != "新结论" {
		t.Fatalf("update snapshot before withdrawal = %+v", update)
	}
	if survey := findFact(ctx.Survey.Facts, created.ID); survey == nil || survey.Summary != "新结论" {
		t.Fatalf("survey before withdrawal = %+v", ctx.Survey.Facts)
	}
	id0, cursor0 := ctx.DeliveryID, ctx.Changes.NextCursor
	hasMore0, pending0 := ctx.Changes.HasMore, ctx.Changes.Pending
	if _, err := s.WithdrawFact(created.ID, "operator", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	stale, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if stale.DeliveryID != id0 || stale.Changes.NextCursor != cursor0 ||
		stale.Changes.HasMore != hasMore0 || stale.Changes.Pending != pending0 {
		t.Fatalf("withdrawal replay moved the delivery: %+v -> %+v", ctx.Changes, stale.Changes)
	}
	row := changeRow(t, stale, created.ID, "update")
	if row.Seq != update.Seq || row.Version != update.Version || !reflect.DeepEqual(row.Fields, update.Fields) {
		t.Fatalf("withdrawal replay changed the row's identity/history: %+v vs %+v", row, update)
	}
	if row.ContentState != DeliveryContentWithdrawn {
		t.Fatalf("withdrawn update content_state = %q, want withdrawn", row.ContentState)
	}
	if row.Title != "" || row.Summary != "" || row.SummaryTruncated || row.ClaimVersion != 0 ||
		row.SourceRef != "" || row.EffectiveAt != nil || row.ObservedAt != nil || row.ClaimEnteredAt != nil {
		t.Fatalf("withdrawn update kept snapshot values: %+v", row)
	}
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"待撤回文档", "新结论", "旧结论", `"claim_version":`} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("withdrawal replay re-exposed %q: %s", gone, raw)
		}
	}
	if !strings.Contains(string(raw), `"content_state":"withdrawn"`) {
		t.Fatalf("withdrawal replay did not state withdrawn: %s", raw)
	}
	survey := findFact(stale.Survey.Facts, created.ID)
	if survey == nil || survey.Withheld == nil || survey.Withheld.Reason != model.WithheldWithdrawn {
		t.Fatalf("survey row after withdrawal = %+v, want withheld withdrawn", survey)
	}
	rawSurvey, err := json.Marshal(*survey)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSurvey), "待撤回文档") || strings.Contains(string(rawSurvey), "新结论") ||
		strings.Contains(string(rawSurvey), "summary_truncated") {
		t.Fatalf("withdrawn survey placeholder leaked content: %s", rawSurvey)
	}
}

// An update row reports the live values with the same actual-cut rule as the
// survey: a title over 160 runes and a summary over 240 are clipped with an
// ellipsis, and only the summary cut is flagged. A short summary whose author
// ended it with "…" is not flagged. Failure would make a clipped current value
// look complete or mark a complete value as cut.
func TestDeliveryChangeDisplayClipsAndFlagsActualTruncation(t *testing.T) {
	s := ledger(t)
	longTitle := strings.Repeat("题", 161)
	over := strings.Repeat("文", 241) + "尾"
	authored := "仅适用于第一版…"
	clipped, err := s.AddFact(model.Fact{Kind: "host", Title: "short", Summary: "旧摘要"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(clipped.ID, func(f *model.Fact) {
		f.Title = longTitle
		f.Summary = over
	}); err != nil {
		t.Fatal(err)
	}
	authoredFact, err := s.AddFact(model.Fact{Kind: "host", Title: "doc-authored", Summary: "初稿"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(authoredFact.ID, func(f *model.Fact) { f.Summary = authored }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	row := changeRow(t, ctx, clipped.ID, "update")
	if row.Title != strings.Repeat("题", 160)+"…" {
		t.Fatalf("title was not clipped to 160 runes + ellipsis: %q (%d runes)", row.Title, len([]rune(row.Title)))
	}
	if row.Summary != strings.Repeat("文", 240)+"…" || !row.SummaryTruncated {
		t.Fatalf("summary clip = %q truncated=%v", row.Summary, row.SummaryTruncated)
	}
	row = changeRow(t, ctx, authoredFact.ID, "update")
	if row.Summary != authored || row.SummaryTruncated {
		t.Fatalf("authored trailing ellipsis was reported as a clip: %q truncated=%v", row.Summary, row.SummaryTruncated)
	}
}

// A visible snapshot must not linger when the live ledger no longer holds the
// fact: replay reports content_state missing and clears every snapshot value.
// A saved payload from before enrichment (no content_state) must gain nothing
// from the live ledger either, so an old delivery cannot suddenly show content
// it never carried. Failure either re-shows stale content or invents fields an
// old payload never had.
func TestDeliveryReplayClearsMissingFactAndDoesNotEnrichOldPayload(t *testing.T) {
	s := ledger(t)
	fact, err := s.AddFact(model.Fact{Kind: "host", Title: "文档甲", Summary: "负责人甲"})
	if err != nil {
		t.Fatal(err)
	}
	// Old payload: an identity-only update row with no display fields.
	oldPayload, err := json.Marshal(Context{
		DeliveryID: "delivery_old",
		Changes: DeliveryChangePage{Changes: []DeliveryChange{{
			Seq: 1, Kind: "fact", ID: fact.ID, Version: 2, Operation: "update", Fields: []string{"summary"},
		}}},
		Survey: FactPage{Facts: []model.Fact{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDelivery("old-reader", store.Delivery{ID: "delivery_old", Payload: oldPayload}); err != nil {
		t.Fatal(err)
	}
	old, err := WorkingContext(s, "old-reader")
	if err != nil {
		t.Fatal(err)
	}
	if old.DeliveryID != "delivery_old" || len(old.Changes.Changes) != 1 {
		t.Fatalf("old payload replay = %+v", old)
	}
	row := old.Changes.Changes[0]
	if row.ContentState != "" || row.Title != "" || row.Summary != "" || row.SummaryTruncated ||
		row.ClaimVersion != 0 || row.SourceRef != "" ||
		row.EffectiveAt != nil || row.ObservedAt != nil || row.ClaimEnteredAt != nil {
		t.Fatalf("old payload gained enrichment: %+v", row)
	}
	rawOld, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	for _, invented := range []string{
		`"content_state":`, `"title":`, `"summary":`, `"claim_version":`, `"source_ref":`,
		`"effective_at":`, `"observed_at":`, `"claim_entered_at":`, `"summary_truncated":`,
	} {
		if strings.Contains(string(rawOld), invented) {
			t.Fatalf("old payload replay invented %s: %s", invented, rawOld)
		}
	}

	// A hand-built pending payload whose visible snapshot names a fact the live
	// ledger does not hold. Replay must clear the snapshot rather than replay it.
	effective := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	observed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	entered := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	missingPayload, err := json.Marshal(Context{
		DeliveryID: "delivery_missing",
		Changes: DeliveryChangePage{Changes: []DeliveryChange{{
			Seq: 7, Kind: "fact", ID: "f_missing", Version: 2, Operation: "update",
			Fields:         []string{"summary"},
			ContentState:   DeliveryContentVisible,
			Title:          "已消失文档",
			Summary:        "已消失负责人",
			ClaimVersion:   2,
			SourceRef:      "audit:gone",
			EffectiveAt:    &effective,
			ObservedAt:     &observed,
			ClaimEnteredAt: &entered,
		}}},
		Survey: FactPage{Facts: []model.Fact{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDelivery("missing-reader", store.Delivery{ID: "delivery_missing", Payload: missingPayload}); err != nil {
		t.Fatal(err)
	}
	missing, err := WorkingContext(s, "missing-reader")
	if err != nil {
		t.Fatal(err)
	}
	if missing.DeliveryID != "delivery_missing" || len(missing.Changes.Changes) != 1 {
		t.Fatalf("missing-fact replay = %+v", missing)
	}
	row = missing.Changes.Changes[0]
	if row.ContentState != DeliveryContentMissing {
		t.Fatalf("missing-fact content_state = %q, want missing", row.ContentState)
	}
	if row.Title != "" || row.Summary != "" || row.SummaryTruncated || row.ClaimVersion != 0 ||
		row.SourceRef != "" || row.EffectiveAt != nil || row.ObservedAt != nil || row.ClaimEnteredAt != nil {
		t.Fatalf("missing-fact row kept snapshot values: %+v", row)
	}
	rawMissing, err := json.Marshal(missing)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"已消失文档", "已消失负责人", "audit:gone", `"effective_at":`, `"observed_at":`, `"claim_entered_at":`} {
		if strings.Contains(string(rawMissing), gone) {
			t.Fatalf("missing-fact replay re-exposed %q: %s", gone, rawMissing)
		}
	}
	if !strings.Contains(string(rawMissing), `"content_state":"missing"`) {
		t.Fatalf("missing-fact replay did not state missing: %s", rawMissing)
	}
}
