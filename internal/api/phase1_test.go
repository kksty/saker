package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestServerTimeIsUncachedAndReportsOneInstantWithOffset(t *testing.T) {
	s, _ := newBindingServer(t)
	start := time.Now()
	rec := call(t, s, http.MethodGet, "/api/time", nil)
	var got struct {
		Now    time.Time `json:"now"`
		UnixMS int64     `json:"unix_ms"`
		Offset int       `json:"utc_offset_seconds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	_, offset := got.Now.Zone()
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" ||
		got.Now.Before(start) || got.Now.After(time.Now()) || got.Now.UnixMilli() != got.UnixMS || got.Offset != offset {
		t.Fatalf("不一致的服务器时刻 %d %s", rec.Code, rec.Body)
	}
}

func TestPhase1LedgerHealthCountsRecordsWithoutReadingOrExposingBodyWhenMetricsDisabled(t *testing.T) {
	s, p := newBindingServer(t)
	s.Metrics = nil
	e := addEvidenceFile(t, p.Store, s.CaseRoot, "in_1/a", "a", "text/plain", []byte("raw-content"))
	addEvidenceFile(t, p.Store, s.CaseRoot, "in_1/b", "b", "text/plain", []byte("raw-content"))
	for _, n := range []int{0, 1} {
		_, err := p.Store.AddFact(model.Fact{Kind: "source", Title: strings.Repeat("甲", model.FactTitleRunes+n), Summary: strings.Repeat("乙", model.FactSummaryRunes+n), EvidenceIDs: []string{e.ID}})
		if err != nil {
			t.Fatal(err)
		}
	}
	rec := call(t, s, http.MethodGet, "/api/phase1/summary", nil)
	var got struct {
		Ledger store.LedgerHealth `json:"ledger"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := store.LedgerHealth{Records: 2, LongTitles: 1, LongSummaries: 1, Evidence: 2, Unreferenced: 1, DuplicateDigests: 1}
	if rec.Code != 200 || got.Ledger != want || strings.Contains(rec.Body.String(), "raw-content") || strings.Contains(rec.Body.String(), "乙") {
		t.Fatalf("汇总应只含计数 %d %s", rec.Code, rec.Body)
	}
}
