package api

// The handoff snapshot has two scopes that used to share one number: what it
// saves (every fact the replaced turn cited, with the record and claim versions
// frozen at handoff time) and what one brief renders on its first screen. The
// builder stopped at 30 facts, so the 31st citation was not in the snapshot at
// all: no id, no version, and no statement that anything was omitted.
//
// This reproduces the boundary with 31 active facts: the saved snapshot must
// carry all 31 ids and versions, the rendered brief may show only the first 30,
// and it must say how many were not expanded and which ids can be read back.

import (
	"fmt"
	"strings"
	"testing"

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
	for i := 0; i < 31; i++ {
		f, err := p.Store.AddFact(model.Fact{
			IntentID: in.ID, Kind: "host",
			Title:   fmt.Sprintf("10.0.0.%d:8080", i+1),
			Summary: fmt.Sprintf("fixture fact %d", i+1),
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

	// Freeze the snapshot through the real handoff gate, so the versions are
	// written by the same transaction a live handoff uses (SaveHandoff), not by
	// the test copying maps around.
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
	omittedID := factIDs[len(factIDs)-1]
	if h.FactVersions[omittedID] == 0 || h.FactClaimVersions[omittedID] == 0 {
		t.Fatalf("the 31st cited fact lost its frozen versions: record=%d claim=%d",
			h.FactVersions[omittedID], h.FactClaimVersions[omittedID])
	}

	section := handoffSection(p.Store.Snapshot(), model.Intent{ID: in.ID}, h, handoffAuthorization{})
	if got := strings.Count(section, "交接时记录 v"); got != handoffFactsShown {
		t.Fatalf("brief rendered %d fact rows, want the first-screen limit %d:\n%s", got, handoffFactsShown, section)
	}
	for _, want := range []string{
		"另有 1 条未展开",
		omittedID,
		"可回查",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("brief does not expose the omitted citation %q:\n%s", want, section)
		}
	}
	if got := strings.Count(section, omittedID); got != 1 {
		t.Fatalf("the omitted fact id appears %d times, want once in the omission notice:\n%s", got, section)
	}
	// The rows that fit still render: the display boundary is the 30th/31st row,
	// not a silent drop somewhere earlier.
	for _, shown := range []string{factIDs[0], factIDs[handoffFactsShown-1]} {
		if !strings.Contains(section, shown) {
			t.Fatalf("brief lost a fact inside the first screen (%s):\n%s", shown, section)
		}
	}
}
