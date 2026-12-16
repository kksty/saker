package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/testutil"
)

// This test runs the real store -> Focus projection -> CLI path instead of a
// hand-built 450-rune fixture. The projection caps a long summary at
// FocusSummaryRunes=240 (title at FocusTitleRunes=160) and marks the clip; the
// CLI must show the 240-rune summary with summary_truncated=true, both version
// labels (claim_version would be 0/omitted here; record_version is present),
// and must not claim a 400-rune summary is complete content.
func TestCLIFocusRealProjectionClipsSummaryAt240(t *testing.T) {
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	in, err := st.CreateIntent(model.Intent{Title: "focus projection"})
	if err != nil {
		t.Fatal(err)
	}
	title := strings.Repeat("题", retrieval.FocusTitleRunes+40)
	summary := strings.Repeat("摘", retrieval.FocusSummaryRunes+60)
	f, err := st.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: title, Summary: summary})
	if err != nil {
		t.Fatal(err)
	}
	// A title-only edit moves the record version without touching the assertion
	// version; make the two counters visibly different in this fixture.
	if _, err := st.UpdateFact(f.ID, func(cur *model.Fact) { cur.Title = title + "（只改标题）" }); err != nil {
		t.Fatal(err)
	}
	_, recordVersion, ok := st.FactVersion(f.ID)
	if !ok || recordVersion == 0 {
		t.Fatalf("fixture fact has no record version: ok=%v version=%d", ok, recordVersion)
	}
	if recordVersion <= 1 {
		t.Fatalf("title-only edit did not move record version: %d", recordVersion)
	}

	page, err := retrieval.Focus(st, retrieval.FocusQuery{Intent: in.ID, Layer: retrieval.FocusCold, Limit: 50})
	if err != nil {
		t.Fatalf("Focus: %v", err)
	}
	var projected *retrieval.FocusFact
	for i := range page.Facts {
		if page.Facts[i].ID == f.ID {
			projected = &page.Facts[i]
			break
		}
	}
	if projected == nil {
		t.Fatalf("fixture fact missing from Focus page: %+v", page.Facts)
	}
	if want := strings.Repeat("题", retrieval.FocusTitleRunes) + "…"; projected.Title != want {
		t.Fatalf("projected title = %q (%d runes), want %d content runes + ellipsis", projected.Title, utf8.RuneCountInString(projected.Title), retrieval.FocusTitleRunes)
	}
	if want := strings.Repeat("摘", retrieval.FocusSummaryRunes) + "…"; projected.Summary != want {
		t.Fatalf("projected summary = %q (%d runes), want %d content runes + ellipsis", projected.Summary, utf8.RuneCountInString(projected.Summary), retrieval.FocusSummaryRunes)
	}
	if !projected.SummaryTruncated || projected.RecordVersion == nil {
		t.Fatalf("projection flags = truncated:%v record_version:%v", projected.SummaryTruncated, projected.RecordVersion)
	}

	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/focus"): string(raw)})
	out, errOut, code := runCLITest(t, srv, "focus", "--intent", in.ID, "--layer", "cold")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	line := cliFindLine(t, out, "type=fact\tscope=focus\tid="+f.ID)
	if want := strings.Repeat("摘", retrieval.FocusSummaryRunes) + "…"; cliFieldValue(line, "summary") != want {
		t.Fatalf("CLI summary = %q (%d runes), want %d content runes + ellipsis: %q", cliFieldValue(line, "summary"), utf8.RuneCountInString(cliFieldValue(line, "summary")), retrieval.FocusSummaryRunes, line)
	}
	if !strings.Contains(line, "summary_truncated=true") {
		t.Fatalf("CLI lost the projection truncation flag: %q", line)
	}
	if got := cliFieldValue(line, "record_version"); got != strconv.FormatUint(recordVersion, 10) {
		t.Fatalf("CLI record_version = %q, want %d: %q", got, recordVersion, line)
	}
	if got := cliFieldValue(line, "claim_version"); got != "1" {
		t.Fatalf("claim_version = %q, want 1 (title edit must not move it): %q", got, line)
	}
}

// This is the CLI-to-HTTP path for facts --ids: the real Saker HTTP handler
// returns the current record version as the top-level `version`, and the CLI
// prints it as record_version next to the row's claim_version. A title-only
// edit moves the former without moving the latter, so the fixture-only test
// above cannot hide a mismatch between the API shape and the decoder.
func TestCLIFactsIDsReadsRealHTTPRecordVersion(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := api.New(st, nil, dir, dir)
	mux := http.NewServeMux()
	s.Register(mux)
	// The CLI's SAKER_BATTLE base is the project-scoped API base; strip that
	// prefix and dispatch into the same handlers the product server uses.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/p/p1/") {
			scoped := r.Clone(r.Context())
			scoped.URL.Path = strings.TrimPrefix(r.URL.Path, "/p/p1")
			mux.ServeHTTP(w, scoped)
			return
		}
		mux.ServeHTTP(w, r)
	})
	srv := testutil.NewServer(t, handler)
	t.Cleanup(srv.Close)

	f, err := st.AddFact(model.Fact{Kind: "note", Title: "before HTTP title"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(f.ID, func(cur *model.Fact) { cur.Title = "after HTTP title" }); err != nil {
		t.Fatal(err)
	}
	_, recordVersion, ok := st.FactVersion(f.ID)
	if !ok || recordVersion <= 1 {
		t.Fatalf("fixture record version = %d, ok=%v", recordVersion, ok)
	}
	out, errOut, code := runCLITestEnv(t, srv, cliTestEnv(srv.URL+"/p/p1/api"), "facts", "--ids", f.ID)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	head := cliFindLine(t, out, "type=fact\tid="+f.ID+"\t")
	if got := cliFieldValue(head, "record_version"); got != strconv.FormatUint(recordVersion, 10) {
		t.Fatalf("CLI record_version = %q, want %d: %q", got, recordVersion, head)
	}
	if got := cliFieldValue(head, "claim_version"); got != "1" {
		t.Fatalf("CLI claim_version = %q, want 1: %q", got, head)
	}
	if !strings.Contains(head, "title=after HTTP title") {
		t.Fatalf("CLI fact head did not carry the title-only edit: %q", head)
	}
}
