package api

// Joint acceptance for B (stigmergy) collaboration with no commander configured.
// Each behaviour already has its own unit case (registration, claim, release,
// notification, dispatch); this scenario joins them in the order a swarm
// actually meets: one executor publishes an unrouted record, a later executor
// discovers it from its own session, cites it as a basis, receives a versioned
// notification, takes over the direction, and the operator dispatches the
// claim. Nothing here may need the commander, and the ledger must keep the
// sources and produced facts across every handover.

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/swarm"
)

func TestSwarmJointCollaborationWithoutCommander(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	if f.srv.Decider != nil {
		t.Fatal("joint acceptance requires the commander to be absent")
	}
	if !f.srv.ReviewsDisabled() {
		t.Fatal("B mode must have the review gate closed for this scenario")
	}
	// The collaboration below happens while dispatch is paused: claims must stay
	// reservations until the project runs, so the concurrent-claim and
	// release steps observe the ledger rather than a live run. Step 6 resumes and
	// checks that the surviving claim becomes the run with no operator dispatch.
	if rec := call(t, f.srv, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}

	// 1. A publishes an observation that no recipient is addressed. The unrouted
	// publication is the record a later executor must still be able to find.
	beforeMessages := len(f.p.Store.Messages(0))
	clue := swarmFact(t, f, model.Fact{Kind: "note", Title: "无人订阅的入口线索", Summary: "A 的原始观察"})
	if after := len(f.p.Store.Messages(0)); after != beforeMessages {
		t.Fatalf("fixture routed a record that should have no recipient: %d -> %d", beforeMessages, after)
	}

	// 2. A registers and claims the next step in the same ledger transaction.
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "沿入口继续", "description": "A 的下一步", "eval": "留下可重放的原始响应",
		"constraints": "沿用项目内置约束",
		"sources":     []map[string]string{{"kind": "fact", "id": clue.ID}},
		"claim":       true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("A register = %d %s", rec.Code, rec.Body.String())
	}
	workA := decodeSwarmIntent(t, rec.Body.Bytes())

	// A produces a partial observation and releases. The work is now visible to
	// peers with its basis, its acceptance and its produced fact intact.
	partial := swarmFact(t, f, model.Fact{
		IntentID: workA.ID, Kind: "host", Title: "入口观察原文", Summary: "状态码 200",
	})
	rec = f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+workA.ID+"/release", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("A release = %d %s", rec.Code, rec.Body.String())
	}

	// 3. B is the later executor. Its own session mailbox shows the record that
	// was never addressed to anyone, and the claimable queue shows the work.
	feed := readAgentSwarmPage[swarm.Feed](t, f, f.tgtID, "/api/swarm/feed?limit=20")
	foundClue := false
	for _, record := range feed.Records {
		if record.ID == clue.ID {
			foundClue = true
		}
	}
	if !foundClue {
		t.Fatalf("B's session feed did not show the unrouted record: %+v", feed.Records)
	}
	queue := readAgentSwarmPage[swarm.Queue](t, f, f.tgtID, "/api/swarm/queue?queue=claimable")
	foundWork := false
	for _, row := range queue.Intents {
		if row.ID == workA.ID {
			foundWork = true
		}
	}
	if !foundWork {
		t.Fatalf("B's session queue did not show the released work: %+v", queue.Intents)
	}

	// B reads the basis by id (closed review keeps an unverified body readable
	// to the session) and registers its own step citing A's records.
	rec = f.call(t, f.tgtID, http.MethodGet, "/api/facts/"+partial.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("B read A's observation = %d %s", rec.Code, rec.Body.String())
	}
	var basis struct {
		Fact model.Fact `json:"fact"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &basis); err != nil {
		t.Fatal(err)
	}
	if basis.Fact.Summary != "状态码 200" || basis.Fact.Status != "unverified" {
		t.Fatalf("B read the basis as %+v; want the unverified original text", basis.Fact)
	}
	rec = f.call(t, f.tgtID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "复核入口", "description": "B 基于 A 的记录", "eval": "能解释该入口的可达性",
		"constraints":      "沿用项目内置约束",
		"sources":          []map[string]string{{"kind": "fact", "id": clue.ID}, {"kind": "fact", "id": partial.ID}},
		"from_fact_ids":    []string{partial.ID},
		"context_fact_ids": []string{clue.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("B register = %d %s", rec.Code, rec.Body.String())
	}
	workB := decodeSwarmIntent(t, rec.Body.Bytes())
	if len(workB.Sources) != 2 || len(workB.FromFactIDs) != 1 || workB.FromFactIDs[0] != partial.ID {
		t.Fatalf("B's basis was not recorded: %+v", workB)
	}

	// 4. B subscribes to A's direction; A changes it again and B's next prompt
	// carries the versioned pointer. Consuming it is the "续交" path: the
	// notice names the id, and the detail is read fresh.
	if rec := f.call(t, f.tgtID, http.MethodPost, "/api/swarm/intents/"+f.target.ID+"/subscribe",
		map[string]any{"intent_ids": []string{workA.ID}}); rec.Code != http.StatusOK {
		t.Fatalf("B subscribe = %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 2; i++ { // claim + release coalesce into one queued pointer
		action := "claim"
		if i == 1 {
			action = "release"
		}
		if rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents/"+workA.ID+"/"+action, nil); rec.Code != http.StatusOK {
			t.Fatalf("A %s = %d %s", action, rec.Code, rec.Body.String())
		}
	}
	notices := noticesOfKind(f.p.Store.PendingFor(f.tgtID.ParticipantID), model.NoticeKindIntent)
	if len(notices) != 1 || notices[0].NoticeIntentID != workA.ID || !strings.Contains(notices[0].Text, "释放") {
		t.Fatalf("B's versioned intent notice = %+v", notices)
	}
	section := f.srv.startupInbox(f.tgtID.ParticipantID, "r_tgt", "", "")
	if !strings.Contains(section, "账本关系变化") || !strings.Contains(section, workA.ID) {
		t.Fatalf("B's prompt did not carry the intent notice: %q", section)
	}
	if left := noticesOfKind(f.p.Store.PendingFor(f.tgtID.ParticipantID), model.NoticeKindIntent); len(left) != 0 {
		t.Fatalf("the notice was not claimed by the prompt: %+v", left)
	}

	// 5. B takes over A's direction. The detail read is the handover record: the
	// source, A's partial output and the acceptance all survive.
	if rec := f.call(t, f.tgtID, http.MethodPost, "/api/swarm/intents/"+workA.ID+"/claim", nil); rec.Code != http.StatusOK {
		t.Fatalf("B claim workA = %d %s", rec.Code, rec.Body.String())
	}
	detail := readSwarmPage[swarm.Detail](t, f, "/api/swarm/intents/"+workA.ID)
	if detail.ClaimedBy != f.tgtID.ParticipantID || detail.Acceptance == "" {
		t.Fatalf("handover detail = %+v", detail.Entry)
	}
	foundSource := false
	for _, source := range detail.Sources {
		if source.ID == clue.ID {
			foundSource = true
		}
	}
	foundOutput := false
	for _, output := range detail.Outputs {
		if output.ID == partial.ID {
			foundOutput = true
		}
	}
	if !foundSource || !foundOutput {
		t.Fatalf("handover lost the ledger record: sources=%+v outputs=%+v", detail.Sources, detail.Outputs)
	}

	// B adds its own observation and releases again; A races B for the same
	// direction. Exactly one claim wins and no run exists yet.
	outputB := swarmFact(t, f, model.Fact{IntentID: workA.ID, Kind: "host", Title: "B 的补充观察"})
	if rec := f.call(t, f.tgtID, http.MethodPost, "/api/swarm/intents/"+workA.ID+"/release", nil); rec.Code != http.StatusOK {
		t.Fatalf("B release = %d %s", rec.Code, rec.Body.String())
	}
	var wg sync.WaitGroup
	codes := make([]int, 0, 2)
	var mu sync.Mutex
	for _, id := range []collab.Identity{f.srcID, f.tgtID} {
		wg.Add(1)
		go func(id collab.Identity) {
			defer wg.Done()
			rec := f.call(t, id, http.MethodPost, "/api/swarm/intents/"+workA.ID+"/claim", nil)
			mu.Lock()
			codes = append(codes, rec.Code)
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	if len(codes) != 2 || !((codes[0] == http.StatusOK && codes[1] == http.StatusConflict) || (codes[1] == http.StatusOK && codes[0] == http.StatusConflict)) {
		t.Fatalf("concurrent claim codes = %v, want exactly one 200 and one 409", codes)
	}
	if runs := f.p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("claims or releases started a run: %+v", runs)
	}
	final := swarmFact(t, f, model.Fact{IntentID: workA.ID, Kind: "host", Title: "接手的最后观察"})
	holder, _ := f.p.Store.GetIntent(workA.ID)
	beforeDispatch := holder.Attempts

	// 6. Resuming the project is enough: the surviving claim is the next step, so
	// the scheduler materialises it into the only run and reuses the claim's
	// generation. Neither a commander nor an operator dispatch is involved.
	if rec := call(t, f.srv, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body.String())
	}
	waitSwarm(t, "恢复后认领没有自动派发", func() bool { return len(f.p.Store.Runs()) > 0 })
	if !f.srv.WaitIdle(5 * time.Second) {
		t.Fatal("fake executor did not finish")
	}
	runs := f.p.Store.Runs()
	if len(runs) != 1 || runs[0].IntentID != workA.ID || runs[0].Generation != beforeDispatch {
		t.Fatalf("runs = %+v; want exactly the dispatched run at the claim generation", runs)
	}
	if page := readSwarmPage[swarm.Queue](t, f, "/api/swarm/queue?queue=claimed"); page.Total != 0 {
		t.Fatalf("dispatch left the claim in the queue: %+v", page)
	}

	// 7. After every handover the ledger still resolves the basis, both produced
	// observations, and the final one. Production is by id, not by a conversation.
	after := readSwarmPage[swarm.Detail](t, f, "/api/swarm/intents/"+workA.ID)
	for _, id := range []string{partial.ID, outputB.ID, final.ID} {
		if _, ok := f.p.Store.FactByID(id); !ok {
			t.Fatalf("produced fact %s was lost after the handovers", id)
		}
		found := false
		for _, output := range after.Outputs {
			if output.ID == id {
				found = true
				if output.RecordVersion == 0 {
					t.Fatalf("output %s has no record version", id)
				}
			}
		}
		if !found {
			t.Fatalf("detail lost output %s: %+v", id, after.Outputs)
		}
	}
	if len(after.Sources) == 0 || after.RecordVersion == 0 {
		t.Fatalf("detail after dispatch = %+v", after.Entry)
	}
}
