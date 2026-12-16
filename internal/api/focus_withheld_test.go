package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

// withheldHotFixture builds a target direction whose hot layer is exactly the
// n facts it requires. Every fact carries distinctive prose, scope, times and a
// source run so a test can tell a cleared withheld row from a row that merely
// happened to be empty.
func withheldHotFixture(t *testing.T, st *store.Store, n int) (model.Intent, []model.Fact) {
	t.Helper()
	producer, err := st.CreateIntent(model.Intent{Title: "focus withheld producer"})
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	effective := observed.Add(24 * time.Hour)
	ids := make([]string, 0, n)
	facts := make([]model.Fact, 0, n)
	for i := 0; i < n; i++ {
		f, err := st.AddFact(model.Fact{
			IntentID:           producer.ID,
			Kind:               "vuln",
			Title:              fmt.Sprintf("secret title %02d", i),
			Summary:            fmt.Sprintf("secret summary %02d ", i) + strings.Repeat("详", 300),
			Doc:                "SECRET-DOC-BODY",
			AppliesTo:          &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/private"},
			SourceRunID:        "run_secret",
			ObservedAt:         &observed,
			EffectiveAt:        &effective,
			DeclaredConfidence: "observed",
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
		facts = append(facts, f)
	}
	target, err := st.CreateIntent(model.Intent{Title: "focus withheld target", FromFactIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	return target, facts
}

// withheldClip is the index cut FocusSummaryRunes applies before a row is
// withheld; the operator's frozen read keeps it while a session row clears it.
func withheldClip(s string) string {
	r := []rune(s)
	if len(r) <= retrieval.FocusSummaryRunes {
		return s
	}
	return string(r[:retrieval.FocusSummaryRunes]) + "…"
}

func withheldParticipant(t *testing.T, intentID string) *collab.Identity {
	t.Helper()
	return &collab.Identity{ProjectID: "p", ParticipantID: "pt_withheld", IntentID: intentID, RunID: "r_withheld"}
}

// withheldCommanderRequest is a commander session request: the agent-surface
// marker with no participant identity, the shape the auth gate hands a session.
func withheldCommanderRequest(path string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return req.WithContext(WithAgentSurface(req.Context()))
}

func withheldPage(t *testing.T, rr *httptest.ResponseRecorder) retrieval.FocusPage {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Fatalf("focus = %d %s", rr.Code, rr.Body.String())
	}
	var page retrieval.FocusPage
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
		t.Fatalf("focus body = %s: %v", rr.Body.String(), err)
	}
	return page
}

// withheldPageTarget returns the one row of the last page and fails if the page
// held anything else: these fixtures cut pages so the changed fact is the only
// row on page 2.
func withheldLastPageRow(t *testing.T, page retrieval.FocusPage, wantID string) retrieval.FocusFact {
	t.Helper()
	if len(page.Facts) != 1 || page.Facts[0].ID != wantID {
		t.Fatalf("page rows = %+v, want only %s", page.Facts, wantID)
	}
	return page.Facts[0]
}

// withheldAssertCleared pins the withheld contract: the row keeps identity,
// heat, reasons and the read path, while every value that belonged to the old
// assertion is gone and cannot be recovered from the JSON.
func withheldAssertCleared(t *testing.T, row retrieval.FocusFact, raw string) {
	t.Helper()
	if row.Title != "" || row.Summary != "" {
		t.Fatalf("withheld row kept prose: %+v", row)
	}
	if row.ClaimVersion != 0 || row.RecordVersion != nil || row.ObservedAt != nil ||
		row.EffectiveAt != nil || row.AppliesTo != nil || row.SourceRun != "" {
		t.Fatalf("withheld row kept assertion metadata: %+v", row)
	}
	if row.SummaryTruncated {
		t.Fatalf("withheld row kept summary_truncated for a summary it no longer shows: %+v", row)
	}
	for _, key := range []string{
		`"title"`, `"summary"`, `"claim_version"`, `"record_version"`,
		`"observed_at"`, `"effective_at"`, `"applies_to"`, `"source_run_id"`,
		`"summary_truncated"`,
	} {
		if strings.Contains(raw, key) {
			t.Fatalf("withheld JSON re-exposed %s: %s", key, raw)
		}
	}
}

// TestFocusSessionWithholdsChangedRowAfterPageCut is the reader-visible failure:
// a cursor snapshot was frozen at assertion v1, the fact was re-stated to v2
// before page 2 was read, and page 2 used to show the stale v1 title/summary as
// if it were current. The session page must instead say assertion_changed,
// point at the id to re-read, and clear the old assertion. The operator read of
// the same cursor is not withheld: the operator may still see the frozen row and
// the ledger keeps the old version.
func TestFocusSessionWithholdsChangedRowAfterPageCut(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, facts := withheldHotFixture(t, st, 4)
	mux := http.NewServeMux()
	s.registerFocusRoutes(mux)
	identity := withheldParticipant(t, in.ID)

	first := withheldPage(t, focusRequest(t, mux, "/api/focus?limit=3", identity))
	if len(first.Facts) != 3 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	seen := map[string]bool{}
	for _, row := range first.Facts {
		seen[row.ID] = true
		if row.Withheld != nil {
			t.Fatalf("visible page-1 row was withheld: %+v", row)
		}
		if row.Title == "" || row.Summary == "" || row.RecordVersion == nil || row.ClaimVersion == 0 {
			t.Fatalf("visible page-1 row lost its assertion: %+v", row)
		}
		if !row.SummaryTruncated {
			t.Fatalf("visible page-1 row lost summary_truncated: %+v", row)
		}
	}
	var target model.Fact
	remaining := 0
	for _, f := range facts {
		if !seen[f.ID] {
			target = f
			remaining++
		}
	}
	if remaining != 1 {
		t.Fatalf("page 1 held %d of %d facts, want one row left for page 2", len(seen), len(facts))
	}
	if _, err := st.UpdateFact(target.ID, func(f *model.Fact) { f.Summary = "rewritten assertion" }); err != nil {
		t.Fatal(err)
	}
	live, _, ok := st.FactVersion(target.ID)
	if !ok || live.ClaimVersion == target.ClaimVersion {
		t.Fatalf("fixture did not advance the claim version: v%d -> v%d", target.ClaimVersion, live.ClaimVersion)
	}

	rr := focusRequest(t, mux, "/api/focus?limit=3&cursor="+first.NextCursor, identity)
	second := withheldPage(t, rr)
	row := withheldLastPageRow(t, second, target.ID)
	if row.Withheld == nil || row.Withheld.Reason != model.WithheldAssertionChanged ||
		row.Withheld.Note != retrieval.FocusWithheldNoteAssertionChanged {
		t.Fatalf("changed row withheld = %+v, want assertion_changed with the re-read note", row.Withheld)
	}
	if !strings.Contains(row.Withheld.Note, "重读") {
		t.Fatalf("assertion_changed note does not say to re-read the current version: %q", row.Withheld.Note)
	}
	if row.Withdrawn || row.Missing {
		t.Fatalf("assertion_changed row state = withdrawn:%v missing:%v, want both false", row.Withdrawn, row.Missing)
	}
	withheldAssertCleared(t, row, rr.Body.String())
	if row.Kind != target.Kind || row.Temperature != retrieval.FocusHot || row.Query != "/api/facts/"+target.ID {
		t.Fatalf("changed row lost identity/heat/read path: %+v", row)
	}
	if !slices.Contains(row.Reasons, retrieval.FocusReasonRequired) {
		t.Fatalf("changed row lost reasons: %+v", row.Reasons)
	}
	for _, leak := range []string{target.Title, target.Summary, "rewritten assertion"} {
		if strings.Contains(rr.Body.String(), leak) {
			t.Fatalf("changed row re-exposed %q: %s", leak, rr.Body.String())
		}
	}

	// The operator and the ledger are not withheld: the same cursor still shows
	// the frozen v1 row in full, and a fresh operator read shows the live v2 row.
	operatorRaw := focusRequest(t, mux, "/api/focus?intent="+in.ID+"&limit=3&cursor="+first.NextCursor, nil)
	operator := withheldPage(t, operatorRaw)
	frozen := withheldLastPageRow(t, operator, target.ID)
	if frozen.Withheld != nil {
		t.Fatalf("operator read was withheld: %+v", frozen)
	}
	if frozen.Title != target.Title || frozen.Summary != withheldClip(target.Summary) || frozen.ClaimVersion != target.ClaimVersion ||
		frozen.RecordVersion == nil || frozen.AppliesTo == nil || frozen.SourceRun != "run_secret" || !frozen.SummaryTruncated {
		t.Fatalf("operator frozen row = %+v, want the complete v%d snapshot", frozen, target.ClaimVersion)
	}
	fresh := withheldPage(t, focusRequest(t, mux, "/api/focus?intent="+in.ID+"&limit=10", nil))
	foundLive := false
	for _, row := range fresh.Facts {
		if row.ID != target.ID {
			continue
		}
		foundLive = true
		if row.Withheld != nil {
			t.Fatalf("operator fresh read was withheld: %+v", row)
		}
		if row.Summary != "rewritten assertion" || row.ClaimVersion != live.ClaimVersion {
			t.Fatalf("operator fresh row = %+v, want live v%d", row, live.ClaimVersion)
		}
	}
	if !foundLive {
		t.Fatalf("operator fresh page did not contain %s", target.ID)
	}
}

// TestFocusSessionWithholdsWithdrawnRowAfterPageCut is the withdrawal case: the
// cursor snapshot still carries the v1 row as active, and the row is withdrawn
// before page 2 is read. The session page must report withdrawn=true with a
// withheld reason and show no old prose; a row that was already withdrawn in the
// snapshot is withheld the same way, and the operator read stays complete.
func TestFocusSessionWithholdsWithdrawnRowAfterPageCut(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, facts := withheldHotFixture(t, st, 4)
	mux := http.NewServeMux()
	s.registerFocusRoutes(mux)
	identity := withheldParticipant(t, in.ID)

	first := withheldPage(t, focusRequest(t, mux, "/api/focus?limit=3", identity))
	if len(first.Facts) != 3 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	seen := map[string]bool{}
	for _, row := range first.Facts {
		seen[row.ID] = true
	}
	var target model.Fact
	remaining := 0
	for _, f := range facts {
		if !seen[f.ID] {
			target = f
			remaining++
		}
	}
	if remaining != 1 {
		t.Fatalf("page 1 held %d of %d facts, want one row left for page 2", len(seen), len(facts))
	}
	if _, err := st.WithdrawFact(target.ID, "operator", "", "fixture withdrawal"); err != nil {
		t.Fatal(err)
	}

	rr := focusRequest(t, mux, "/api/focus?limit=3&cursor="+first.NextCursor, identity)
	second := withheldPage(t, rr)
	row := withheldLastPageRow(t, second, target.ID)
	if row.Withheld == nil || row.Withheld.Reason != model.WithheldWithdrawn ||
		row.Withheld.Note != retrieval.FocusWithheldNoteWithdrawn {
		t.Fatalf("withdrawn row withheld = %+v, want withdrawn", row.Withheld)
	}
	if !row.Withdrawn || row.Missing {
		t.Fatalf("withdrawn row state = withdrawn:%v missing:%v, want withdrawn only", row.Withdrawn, row.Missing)
	}
	withheldAssertCleared(t, row, rr.Body.String())
	for _, leak := range []string{target.Title, target.Summary} {
		if strings.Contains(rr.Body.String(), leak) {
			t.Fatalf("withdrawn row re-exposed %q: %s", leak, rr.Body.String())
		}
	}

	// A fresh session read of the now-withdrawn row is withheld as well; the live
	// state, not the frozen cursor, is the authority.
	fresh := withheldPage(t, focusRequest(t, mux, "/api/focus?limit=10", identity))
	found := false
	for _, row := range fresh.Facts {
		if row.ID != target.ID {
			continue
		}
		found = true
		if row.Withheld == nil || row.Withheld.Reason != model.WithheldWithdrawn || !row.Withdrawn || row.Missing {
			t.Fatalf("fresh session row for withdrawn fact = %+v", row)
		}
		if row.Title != "" || row.Summary != "" {
			t.Fatalf("fresh session row kept withdrawn prose: %+v", row)
		}
	}
	if !found {
		t.Fatalf("fresh session page did not contain %s", target.ID)
	}
}

// TestFocusSessionWithholdsMissingReferenceRow covers a referenced premise that
// is not in the ledger at all. The projection already marks it missing; a
// session must also get the withheld reason so the row is not read as an empty
// fact. A commander (agent surface without a participant identity) sees the same
// withheld row, and the operator sees the projection's missing row without a
// withheld marker.
func TestFocusSessionWithholdsMissingReferenceRow(t *testing.T) {
	s, st := newFocusTestServer(t)
	producer, err := st.CreateIntent(model.Intent{Title: "focus missing producer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{IntentID: producer.ID, Kind: "note", Title: "unrelated cold row"}); err != nil {
		t.Fatal(err)
	}
	const missingID = "f_missing_focus_ref"
	in, err := st.CreateIntent(model.Intent{Title: "focus missing target", FromFactIDs: []string{missingID}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerFocusRoutes(mux)
	identity := withheldParticipant(t, in.ID)

	rr := focusRequest(t, mux, "/api/focus?limit=10", identity)
	page := withheldPage(t, rr)
	row := withheldLastPageRow(t, page, missingID)
	if row.Withheld == nil || row.Withheld.Reason != model.WithheldMissing ||
		row.Withheld.Note != retrieval.FocusWithheldNoteMissing {
		t.Fatalf("missing row withheld = %+v, want missing", row.Withheld)
	}
	if !row.Missing || row.Withdrawn {
		t.Fatalf("missing row state = withdrawn:%v missing:%v, want missing only", row.Withdrawn, row.Missing)
	}
	withheldAssertCleared(t, row, rr.Body.String())
	if row.Temperature != retrieval.FocusHot || row.Query != "/api/facts/"+missingID ||
		!slices.Contains(row.Reasons, retrieval.FocusReasonRequired) {
		t.Fatalf("missing row lost heat/reasons/read path: %+v", row)
	}

	// The commander is a harness session too: no participant identity, but its
	// page must withhold the same row as the participant's.
	commanderReq := withheldCommanderRequest("/api/focus?intent=" + in.ID + "&limit=10")
	commanderRec := httptest.NewRecorder()
	mux.ServeHTTP(commanderRec, commanderReq)
	commander := withheldPage(t, commanderRec)
	commanderRow := withheldLastPageRow(t, commander, missingID)
	if commanderRow.Withheld == nil || commanderRow.Withheld.Reason != model.WithheldMissing || !commanderRow.Missing {
		t.Fatalf("commander missing row = %+v, want withheld missing", commanderRow)
	}

	// The operator is not a session read: the projection's missing row is honest
	// about its state but is not withheld and gets the same reason-free shape as
	// before this change.
	operator := withheldPage(t, focusRequest(t, mux, "/api/focus?intent="+in.ID+"&limit=10", nil))
	operatorRow := withheldLastPageRow(t, operator, missingID)
	if operatorRow.Withheld != nil {
		t.Fatalf("operator missing row was withheld: %+v", operatorRow)
	}
	if !operatorRow.Missing || operatorRow.Withdrawn {
		t.Fatalf("operator missing row state = %+v", operatorRow)
	}
}

// TestFocusOperatorReadIsNotWithheld pins the role boundary on a row that was
// already withdrawn before any read: the operator sees the complete record
// (title, summary, scope, versions), while both session faces (participant and
// commander) see the withdrawn placeholder. Withholding is a session projection,
// not a ledger state.
func TestFocusOperatorReadIsNotWithheld(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, facts := withheldHotFixture(t, st, 2)
	withdrawn := facts[0]
	if _, err := st.WithdrawFact(withdrawn.ID, "operator", "", "fixture withdrawal"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerFocusRoutes(mux)

	operator := withheldPage(t, focusRequest(t, mux, "/api/focus?intent="+in.ID+"&limit=10", nil))
	var operatorRow *retrieval.FocusFact
	for i := range operator.Facts {
		if operator.Facts[i].ID == withdrawn.ID {
			operatorRow = &operator.Facts[i]
		}
	}
	if operatorRow == nil {
		t.Fatalf("operator page did not contain the withdrawn row: %+v", operator.Facts)
	}
	if operatorRow.Withheld != nil {
		t.Fatalf("operator read was withheld: %+v", operatorRow)
	}
	if operatorRow.Title != withdrawn.Title || operatorRow.Summary != withheldClip(withdrawn.Summary) {
		t.Fatalf("operator row lost its prose: %+v", operatorRow)
	}
	if !operatorRow.Withdrawn || operatorRow.Missing || operatorRow.RecordVersion == nil ||
		operatorRow.ClaimVersion == 0 || operatorRow.AppliesTo == nil || operatorRow.SourceRun != "run_secret" {
		t.Fatalf("operator row lost state/metadata: %+v", operatorRow)
	}

	for name, rr := range map[string]*httptest.ResponseRecorder{
		"participant": focusRequest(t, mux, "/api/focus?limit=10", withheldParticipant(t, in.ID)),
		"commander": func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, withheldCommanderRequest("/api/focus?intent="+in.ID+"&limit=10"))
			return rec
		}(),
	} {
		page := withheldPage(t, rr)
		var row *retrieval.FocusFact
		for i := range page.Facts {
			if page.Facts[i].ID == withdrawn.ID {
				row = &page.Facts[i]
			}
		}
		if row == nil {
			t.Fatalf("%s page did not contain the withdrawn row: %+v", name, page.Facts)
		}
		if row.Withheld == nil || row.Withheld.Reason != model.WithheldWithdrawn || !row.Withdrawn || row.Missing {
			t.Fatalf("%s withdrawn row = %+v", name, row)
		}
		if row.Title != "" || row.Summary != "" || row.AppliesTo != nil || row.RecordVersion != nil ||
			row.ClaimVersion != 0 || row.SourceRun != "" || row.ObservedAt != nil || row.EffectiveAt != nil {
			t.Fatalf("%s withheld row kept assertion values: %+v", name, row)
		}
	}
}

// TestWriteFocusRedactsWithdrawnAndMissingRows covers the on-disk `.saker/focus`
// pages a restored or handed-off case reads. Failure guarded: those pages used
// to keep a withdrawn row's title/summary (and had no way to say why a missing
// row was empty), so a model that lost the API saw withdrawn prose as current
// knowledge. The same withheld placeholder and cleanup as the live session page
// must be written to disk; a live row keeps its full index entry.
func TestWriteFocusRedactsWithdrawnAndMissingRows(t *testing.T) {
	_, st := newFocusTestServer(t)
	producer, err := st.CreateIntent(model.Intent{Title: "focus disk producer"})
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Date(2026, 4, 2, 8, 0, 0, 0, time.UTC)
	effective := observed.Add(48 * time.Hour)
	live, err := st.AddFact(model.Fact{
		IntentID:    producer.ID,
		Kind:        "vuln",
		Title:       "live title",
		Summary:     strings.Repeat("新", 300),
		Doc:         "SECRET-LIVE-DOC",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/live"},
		SourceRunID: "run_live",
		ObservedAt:  &observed,
		EffectiveAt: &effective,
	})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := st.AddFact(model.Fact{
		IntentID:    producer.ID,
		Kind:        "vuln",
		Title:       "withdrawn title",
		Summary:     strings.Repeat("旧", 300),
		Doc:         "SECRET-WITHDRAWN-DOC",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/old"},
		SourceRunID: "run_withdrawn",
		ObservedAt:  &observed,
		EffectiveAt: &effective,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(withdrawn.ID, "operator", "", "fixture withdrawal"); err != nil {
		t.Fatal(err)
	}
	const missingID = "f_missing_disk_ref"
	in, err := st.CreateIntent(model.Intent{
		Title:       "focus disk target",
		FromFactIDs: []string{live.ID, withdrawn.ID, missingID},
	})
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	if err := writeFocusFiles(workDir, st.Snapshot(), in.ID); err != nil {
		t.Fatal(err)
	}
	manifest := readFocusManifest(t, workDir)
	if manifest.Hot != 3 || manifest.Indexed != 3 || len(manifest.Pages) == 0 {
		t.Fatalf("manifest = %+v, want three hot rows on disk", manifest)
	}
	rows := map[string]retrieval.FocusFact{}
	for _, rel := range manifest.Pages {
		raw, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("page %s: %v", rel, err)
		}
		if strings.Contains(string(raw), withdrawn.Title) || strings.Contains(string(raw), "旧") ||
			strings.Contains(string(raw), "SECRET-WITHDRAWN-DOC") || strings.Contains(string(raw), "SECRET-LIVE-DOC") {
			t.Fatalf("page %s leaked withdrawn prose or a doc body: %s", rel, raw)
		}
		var page focusPageFile
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("page %s: %v", rel, err)
		}
		for _, row := range page.Facts {
			rows[row.ID] = row
		}
	}
	onDisk, ok := rows[withdrawn.ID]
	if !ok {
		t.Fatalf("withdrawn row missing from focus pages: %+v", rows)
	}
	if onDisk.Withheld == nil || onDisk.Withheld.Reason != model.WithheldWithdrawn ||
		onDisk.Withheld.Note != retrieval.FocusWithheldNoteWithdrawn {
		t.Fatalf("on-disk withdrawn row withheld = %+v, want withdrawn", onDisk.Withheld)
	}
	if !onDisk.Withdrawn || onDisk.Missing {
		t.Fatalf("on-disk withdrawn row state = withdrawn:%v missing:%v", onDisk.Withdrawn, onDisk.Missing)
	}
	if onDisk.Title != "" || onDisk.Summary != "" || onDisk.ClaimVersion != 0 || onDisk.RecordVersion != nil ||
		onDisk.ObservedAt != nil || onDisk.EffectiveAt != nil || onDisk.AppliesTo != nil || onDisk.SourceRun != "" ||
		onDisk.SummaryTruncated {
		t.Fatalf("on-disk withdrawn row kept assertion values: %+v", onDisk)
	}
	if onDisk.Kind != withdrawn.Kind || onDisk.Temperature != retrieval.FocusHot || onDisk.Query != "/api/facts/"+withdrawn.ID ||
		!slices.Contains(onDisk.Reasons, retrieval.FocusReasonRequired) {
		t.Fatalf("on-disk withdrawn row lost identity/heat/reasons/read path: %+v", onDisk)
	}

	onDiskMissing, ok := rows[missingID]
	if !ok {
		t.Fatalf("missing row missing from focus pages: %+v", rows)
	}
	if onDiskMissing.Withheld == nil || onDiskMissing.Withheld.Reason != model.WithheldMissing ||
		onDiskMissing.Withheld.Note != retrieval.FocusWithheldNoteMissing {
		t.Fatalf("on-disk missing row withheld = %+v, want missing", onDiskMissing.Withheld)
	}
	if !onDiskMissing.Missing || onDiskMissing.Withdrawn || onDiskMissing.Title != "" || onDiskMissing.Summary != "" ||
		onDiskMissing.SummaryTruncated || onDiskMissing.Query != "/api/facts/"+missingID {
		t.Fatalf("on-disk missing row = %+v", onDiskMissing)
	}

	// The live row keeps its full index entry: SummaryTruncated is still set by
	// the FocusSummaryRunes cut and no withheld marker is attached.
	onDiskLive, ok := rows[live.ID]
	if !ok {
		t.Fatalf("live row missing from focus pages: %+v", rows)
	}
	if onDiskLive.Withheld != nil || onDiskLive.Withdrawn || onDiskLive.Missing {
		t.Fatalf("on-disk live row was withheld: %+v", onDiskLive)
	}
	if onDiskLive.Title != "live title" || onDiskLive.SummaryTruncated != true {
		t.Fatalf("on-disk live row = %+v, want title and summary_truncated", onDiskLive)
	}
	if want := strings.Repeat("新", retrieval.FocusSummaryRunes) + "…"; onDiskLive.Summary != want {
		t.Fatalf("on-disk live summary = %q, want the %d-rune cut", onDiskLive.Summary, retrieval.FocusSummaryRunes)
	}
	if onDiskLive.ClaimVersion != live.ClaimVersion || onDiskLive.RecordVersion == nil ||
		onDiskLive.AppliesTo == nil || onDiskLive.AppliesTo.Label() != "endpoint:/api/live" ||
		onDiskLive.SourceRun != "run_live" || onDiskLive.ObservedAt == nil || onDiskLive.EffectiveAt == nil {
		t.Fatalf("on-disk live row lost metadata: %+v", onDiskLive)
	}
}
