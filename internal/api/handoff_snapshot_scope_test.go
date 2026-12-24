package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestHandoffSnapshotSavesAllFactsWhileTheFirstScreenNamesTheOmission(t *testing.T) {
	s, p := newBindingServer(t)

	in, err := p.Store.CreateIntent(model.Intent{Title: "31 条事实的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(src.ID, func(r *model.Run) {
		r.BriefPath = ".saker/briefs/" + r.ID + ".md"
	}); err != nil {
		t.Fatal(err)
	}
	var factIDs []string
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 31; i++ {
		f, err := p.Store.AddFact(model.Fact{
			IntentID: in.ID, Kind: "host",
			Title:     fmt.Sprintf("10.0.0.%d:8080", i+1),
			Summary:   fmt.Sprintf("fixture fact %d", i+1),
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		factIDs = append(factIDs, f.ID)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID, i.Attempts = model.StatusPending, src.ID, 1
	}); err != nil {
		t.Fatal(err)
	}

	held, err := p.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := s.buildHandoff(held, "")
	if got := len(snapshot.Facts); got != 31 {
		t.Fatalf("buildHandoff collected %d facts, want all 31 (the 31st citation must not be dropped)", got)
	}
	saved, err := p.Store.SaveHandoff(in.ID, 0, snapshot, held.HandoffOperation)
	if err != nil {
		t.Fatal(err)
	}
	h := *saved.Handoff
	if len(h.Facts) != 31 || len(h.FactVersions) != 31 || len(h.FactClaimVersions) != 31 {
		t.Fatalf("saved snapshot scope = facts %d / record versions %d / claim versions %d, want 31 each",
			len(h.Facts), len(h.FactVersions), len(h.FactClaimVersions))
	}
	omittedID := factIDs[0]
	if h.FactVersions[omittedID] == 0 || h.FactClaimVersions[omittedID] == 0 {
		t.Fatalf("the omitted fact lost its frozen versions: record=%d claim=%d",
			h.FactVersions[omittedID], h.FactClaimVersions[omittedID])
	}

	section := handoffSection(p.Store.Snapshot(), model.Intent{ID: in.ID}, h, handoffAuthorization{})
	if got := strings.Count(section, "交接时记录 v"); got != handoffFactsShown {
		t.Fatalf("brief rendered %d fact rows, want the first-screen limit %d:\n%s", got, handoffFactsShown, section)
	}
	for _, want := range []string{
		"另有 1 条未展开",
		omittedID,
		"可按 ID 读取当前账本",
		"旧版本可按显式 claim_version/record_version 读取核对",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("brief does not expose the omitted citation %q:\n%s", want, section)
		}
	}
	if got := strings.Count(section, omittedID); got != 1 {
		t.Fatalf("the omitted fact id appears %d times, want once in the omission notice:\n%s", got, section)
	}
	newest, secondNewest, oldestShown := factIDs[len(factIDs)-1], factIDs[len(factIDs)-2], factIDs[1]
	for _, shown := range []string{newest, secondNewest, oldestShown} {
		if !strings.Contains(section, "### "+shown) {
			t.Fatalf("brief lost a fact inside the first screen (%s):\n%s", shown, section)
		}
	}
	if strings.Contains(section, "### "+omittedID) {
		t.Fatalf("brief rendered the oldest fact beyond the first screen:\n%s", section)
	}
	firstAt := strings.Index(section, "### "+newest)
	secondAt := strings.Index(section, "### "+secondNewest)
	lastAt := strings.Index(section, "### "+oldestShown)
	if firstAt < 0 || secondAt < 0 || lastAt < 0 || !(firstAt < secondAt && secondAt < lastAt) {
		t.Fatalf("first-screen facts are not newest-first (newest=%d second=%d last=%d):\n%s",
			firstAt, secondAt, lastAt, section)
	}
	if !strings.Contains(section, "另有 1 条未展开（"+omittedID+"）") {
		t.Fatalf("omission list is not ordered with the displayed rows:\n%s", section)
	}
}
