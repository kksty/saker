package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/swarm"
)

func readSwarmPage[T any](t *testing.T, f *agentFixture, path string) T {
	t.Helper()
	rec := call(t, f.srv, http.MethodGet, path, nil)
	var page T
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

// A publication may never produce a recipient message. A frozen feed page
// still finds it, while a subsequent withdrawal must hide its old text.
func TestSwarmFeedReadsUnroutedPublicationsAndCurrentVisibility(t *testing.T) {
	f := newAgentFixture(t)
	if rec := call(t, f.srv, http.MethodGet, "/api/swarm/feed", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled feed = %d", rec.Code)
	}
	enableSwarm(t, f)
	f.srv.SetReviewsDisabled(true)
	now := time.Now()
	older := swarmFact(t, f, model.Fact{Title: "旧线索", Summary: "旧说明", CreatedAt: now.Add(-time.Minute)})
	item := swarmFact(t, f, model.Fact{Title: "共享线索", Summary: "可回看说明", CreatedAt: now})
	private := swarmFact(t, f, model.Fact{Title: "未核验正文", Summary: "未核验摘要", Kind: "host", CreatedAt: now.Add(time.Minute)})
	verified := swarmFact(t, f, model.Fact{Title: "已核验正文", Summary: "已核验摘要", Kind: "host", CreatedAt: now.Add(2 * time.Minute)})
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: verified.ID, Verdict: "pass"}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range f.p.Store.Messages(100) {
		if msg.NoticeFactID == item.ID {
			t.Fatalf("fixture unexpectedly routed the shared clue: %+v", msg)
		}
	}
	// The same shared mailbox is on the participant face: an executor in its
	// session reads the record even though no notification was addressed to it.
	rec := f.call(t, f.srcID, http.MethodGet, "/api/swarm/feed?limit=10", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participant feed = %d %s", rec.Code, rec.Body.String())
	}
	var participantFeed swarm.Feed
	if err := json.Unmarshal(rec.Body.Bytes(), &participantFeed); err != nil {
		t.Fatal(err)
	}
	foundUnrouted := false
	for _, record := range participantFeed.Records {
		if record.ID == item.ID {
			foundUnrouted = true
			break
		}
	}
	if !foundUnrouted {
		t.Fatalf("participant feed did not expose the unrouted record: %+v", participantFeed.Records)
	}
	before := f.p.Store.Watermark()
	page := readSwarmPage[swarm.Feed](t, f, "/api/swarm/feed?limit=3")
	if page.Total != 4 || !page.HasMore || page.NextCursor == "" || len(page.Records) != 3 {
		t.Fatalf("first page = %+v", page)
	}
	record := page.Records[0]
	if record.ID != verified.ID || record.ReviewLabel != "已核验" || record.Title != verified.Title || record.Summary != verified.Summary {
		t.Fatalf("verified entry = %+v", record)
	}
	record = page.Records[1]
	if record.ID != private.ID || record.ReviewLabel != "未核验（复核关闭）" || record.Title != "" || record.Summary != "" || record.RecordVersion == 0 {
		t.Fatalf("unverified entry = %+v", record)
	}
	record = page.Records[2]
	if record.ID != item.ID || record.Title != item.Title || record.Summary != item.Summary || !strings.HasPrefix(record.ReviewLabel, "线索") {
		t.Fatalf("shared clue = %+v", record)
	}
	if after := f.p.Store.Watermark(); before != after {
		t.Fatalf("reading feed wrote to ledger: %+v -> %+v", before, after)
	}

	if _, err := f.p.Store.WithdrawFact(older.ID, f.srcID.ParticipantID, f.srcID.RunID, "更正线索"); err != nil {
		t.Fatal(err)
	}
	next := readSwarmPage[swarm.Feed](t, f, "/api/swarm/feed?limit=2&cursor="+url.QueryEscape(page.NextCursor))
	if next.Version != page.Version || len(next.Records) != 1 || next.Records[0].ID != older.ID ||
		next.Records[0].ReviewLabel != "已撤回" || next.Records[0].Title != "" || next.Records[0].Summary != "" {
		t.Fatalf("continued page = %+v", next)
	}

	detail := readSwarmPage[swarm.Detail](t, f, "/api/swarm/intents/"+f.src.ID)
	for _, output := range detail.Outputs {
		if (output.ID == private.ID || output.ID == older.ID) && output.Title != "" {
			t.Fatalf("relationship projection exposes assertion title: %+v", output)
		}
	}
}

// Pending status alone misses retryable intents and includes held intents.
// Both queues must use ledger state before paging and track the same claim.
// The project is paused for this case: B dispatches a claim as soon as the
// project runs (covered by the self-cycle tests), and this one is about the
// queue projection, which must not start runs by itself.
func TestSwarmQueueFollowsClaimAndReleaseWhileDispatchIsPaused(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	f.srv.SetPaused(true)
	for _, id := range []string{f.src.ID, f.target.ID} {
		if _, err := f.p.Store.UpdateIntent(id, func(in *model.Intent) { in.Hold = true }); err != nil {
			t.Fatal(err)
		}
	}
	free := mustIntentForSwarm(t, f, "可认领")
	held := mustIntentForSwarm(t, f, "已暂停认领")
	if _, err := f.p.Store.UpdateIntent(held.ID, func(in *model.Intent) { in.Hold = true }); err != nil {
		t.Fatal(err)
	}
	failed := mustIntentForSwarm(t, f, "待重试")
	if _, err := f.p.Store.UpdateIntent(failed.ID, func(in *model.Intent) { in.Status = model.StatusFailed }); err != nil {
		t.Fatal(err)
	}
	waiting := mustIntentForSwarm(t, f, "待派发")
	before := len(f.p.Store.Runs())
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+waiting.ID+"/claim", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	path := "/api/swarm/queue?queue=claimable"
	page := readSwarmPage[swarm.Queue](t, f, path+"&limit=1")
	if len(page.Intents) != 1 || page.Intents[0].ID != free.ID || !page.HasMore {
		t.Fatalf("first queue page = %+v", page)
	}
	second := readSwarmPage[swarm.Queue](t, f, path+"&limit=1&cursor="+url.QueryEscape(page.NextCursor))
	if len(second.Intents) != 1 || second.Intents[0].ID != failed.ID || second.HasMore {
		t.Fatalf("second queue page = %+v", second)
	}
	waitingPath := "/api/swarm/queue?queue=claimed"
	claimed := readSwarmPage[swarm.Queue](t, f, waitingPath)
	if len(claimed.Intents) != 1 || claimed.Intents[0].ID != waiting.ID || claimed.Intents[0].ClaimedBy != f.srcID.ParticipantID {
		t.Fatalf("claimed queue = %+v", claimed)
	}
	rec = f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+waiting.ID+"/release", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release = %d %s", rec.Code, rec.Body.String())
	}
	if page := readSwarmPage[swarm.Queue](t, f, waitingPath); page.Total != 0 {
		t.Fatalf("waiting after release = %+v", page)
	}
	released := readSwarmPage[swarm.Queue](t, f, path)
	if len(released.Intents) != 3 || released.Intents[2].ID != waiting.ID {
		t.Fatalf("claimable after release = %+v", released)
	}
	if after := len(f.p.Store.Runs()); after != before {
		t.Fatalf("claim and release created runs: %d -> %d", before, after)
	}
}

// A reservation is visible to the operator before a run exists, and the
// operator's explicit dispatch entry still honours the pause. B fixes the review
// gate closed, so an unverified premise no longer blocks a dispatch; the
// project pause still does. The claim is released before resume because a
// running B project would materialise it on its own.
func TestSwarmOperatorDispatchHonorsPauseAndReview(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	if rec := call(t, f.srv, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}
	if f.srv.Decider != nil {
		t.Fatal("unexpected commander in fixture")
	}
	if _, err := f.p.SetPremisePolicy(model.PremiseVerifiedOnly); err != nil {
		t.Fatal(err)
	}
	premise := swarmFact(t, f, model.Fact{Kind: "host", Title: "测试记录"})
	in, err := f.p.Store.CreateIntent(model.Intent{
		Title: "检查测试记录", Eval: "返回本地夹具的结果", FromFactIDs: []string{premise.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/intents/" + in.ID + "/run"
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+in.ID+"/claim", nil); rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	detail := readSwarmPage[swarm.Detail](t, f, "/api/swarm/intents/"+in.ID)
	if !detail.AwaitingDispatch || detail.Attempts != 1 || detail.RunID != "" {
		t.Fatalf("reservation = %+v", detail.Entry)
	}
	if !f.srv.ReviewsDisabled() {
		t.Fatal("B mode must keep the review gate closed")
	}
	if rec := f.call(t, f.srcID, http.MethodPost, path, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("participant dispatch = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, f.srv, http.MethodPost, path, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "暂停") {
		t.Fatalf("dispatch while paused = %d %s", rec.Code, rec.Body.String())
	}
	if len(f.p.Store.Runs()) != 0 {
		t.Fatal("a reservation or rejected request created a run")
	}
	if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+in.ID+"/release", nil); rec.Code != http.StatusOK {
		t.Fatalf("release = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, f.srv, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body.String())
	}
	rec := call(t, f.srv, http.MethodPost, path, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator dispatch = %d %s", rec.Code, rec.Body.String())
	}
	if !f.srv.WaitIdle(3 * time.Second) {
		t.Fatal("fake executor did not finish")
	}
	runs := f.p.Store.Runs()
	cur, _ := f.p.Store.GetIntent(in.ID)
	if len(runs) != 1 || runs[0].IntentID != in.ID || runs[0].Generation != cur.Attempts {
		t.Fatalf("runs = %+v, want the single explicitly dispatched run", runs)
	}
	if page := readSwarmPage[swarm.Queue](t, f, "/api/swarm/queue?queue=claimed"); page.Total != 0 {
		t.Fatalf("dispatch left the reservation in the queue: %+v", page)
	}
}
