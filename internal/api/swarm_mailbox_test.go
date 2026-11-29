package api

// The shared mailbox is part of an executor's session, not only the console.
// An executor that joins after an unrouted publication must be able to look it
// back, and browsing the queue must neither start a run nor address a message
// to anyone. The participant mux is the same face a run calls with its own
// per-run identity, so these cases use it directly.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/swarm"
)

func issueSwarmIdentity(t *testing.T, f *agentFixture, in model.Intent, runID string) collab.Identity {
	t.Helper()
	id, err := f.srv.Collab.Issue(collab.Identity{
		ProjectID: f.p.ID, ParticipantID: collab.ParticipantID(in.ID),
		IntentID: in.ID, RunID: runID, Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func readAgentSwarmPage[T any](t *testing.T, f *agentFixture, id collab.Identity, path string) T {
	t.Helper()
	rec := f.call(t, id, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
	}
	var page T
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestSwarmSessionMailboxLetsALateExecutorLookBack(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	// Both records were published before the late participant existed. The clue
	// has no recipients at all; the verified host row has a readable body.
	clue := swarmFact(t, f, model.Fact{Kind: "note", Title: "无收件人线索", Summary: "后来者可回看"})
	verified := swarmFact(t, f, model.Fact{Kind: "host", Title: "已核验入口", Summary: "已核验正文"})
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: verified.ID, Verdict: "pass"}); err != nil {
		t.Fatal(err)
	}
	claimable := mustIntentForSwarm(t, f, "后来者可认领")

	lateIntent := mustIntentForSwarm(t, f, "后来加入的执行者")
	late := issueSwarmIdentity(t, f, lateIntent, "r_late")

	messagesBefore, runsBefore := len(f.p.Store.Messages(0)), len(f.p.Store.Runs())
	beforeReads := f.p.Store.Watermark()

	feed := readAgentSwarmPage[swarm.Feed](t, f, late, "/api/swarm/feed?limit=10")
	byID := map[string]swarm.FeedRecord{}
	for _, record := range feed.Records {
		byID[record.ID] = record
	}
	if got := byID[clue.ID]; got.Title != clue.Title || got.Summary != clue.Summary || got.Status != "unverified" {
		t.Fatalf("late executor's clue row = %+v", got)
	}
	if got := byID[verified.ID]; got.Title != verified.Title || got.Summary != verified.Summary || got.ReviewLabel != "已核验" {
		t.Fatalf("late executor's verified row = %+v", got)
	}

	// Paging is the same contract the console uses: the cursor names a fixed
	// record window and the next read resolves the current version again.
	first := readAgentSwarmPage[swarm.Feed](t, f, late, "/api/swarm/feed?limit=1")
	if !first.HasMore || first.NextCursor == "" || len(first.Records) != 1 {
		t.Fatalf("first session page = %+v", first)
	}
	second := readAgentSwarmPage[swarm.Feed](t, f, late, "/api/swarm/feed?limit=1&cursor="+first.NextCursor)
	if len(second.Records) != 1 || second.Records[0].ID == first.Records[0].ID {
		t.Fatalf("second session page = %+v", second)
	}

	// The same participant reads the shared queue and sees work it never
	// received a notice about.
	queue := readAgentSwarmPage[swarm.Queue](t, f, late, "/api/swarm/queue?queue=claimable")
	found := false
	for _, row := range queue.Intents {
		if row.ID == claimable.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("late executor's claimable queue = %+v", queue.Intents)
	}
	// Reading is a pure projection: feed, pages and queue wrote nothing.
	if f.p.Store.Watermark() != beforeReads {
		t.Fatal("reading the shared mailbox wrote to the ledger")
	}
	if after := len(f.p.Store.Messages(0)); after != messagesBefore {
		t.Fatalf("reading the shared mailbox addressed messages: %d -> %d", messagesBefore, after)
	}
	if after := len(f.p.Store.Runs()); after != runsBefore {
		t.Fatalf("reading the shared mailbox created runs: %d -> %d", runsBefore, after)
	}

	// Claiming is still the existing reservation and starts no run.
	if rec := f.call(t, late, http.MethodPost, "/api/swarm/intents/"+claimable.ID+"/claim", nil); rec.Code != http.StatusOK {
		t.Fatalf("late claim = %d %s", rec.Code, rec.Body.String())
	}
	claimed := readAgentSwarmPage[swarm.Queue](t, f, late, "/api/swarm/queue?queue=claimed")
	if len(claimed.Intents) != 1 || claimed.Intents[0].ID != claimable.ID || claimed.Intents[0].ClaimedBy != late.ParticipantID {
		t.Fatalf("claimed queue after late claim = %+v", claimed.Intents)
	}

	if after := len(f.p.Store.Runs()); after != runsBefore {
		t.Fatalf("a claim started a run: %d -> %d", runsBefore, after)
	}
}

func TestSwarmSessionMailboxIsAbsentWhenTheProjectHasNotOptedIn(t *testing.T) {
	f := newAgentFixture(t)
	for _, path := range []string{
		"/api/swarm/feed",
		"/api/swarm/queue?queue=claimable",
	} {
		rec := f.call(t, f.srcID, http.MethodGet, path, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s on an A-mode project = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	enableSwarm(t, f)
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/swarm/queue?queue=bogus", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid queue = %d %s", rec.Code, rec.Body.String())
	}
}
