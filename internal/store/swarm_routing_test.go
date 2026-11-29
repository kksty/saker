package store

// Behaviour tests for the swarm (B mode) outbox. They exercise the same
// temporary SQLite ledger as the A-mode routing tests: intent changes are
// delivered to explicit subscribers and to directions that share the changed
// direction's recorded material, coalescing and queue pressure behave like the
// fact outbox, and the A-mode entry point stays silent about intent changes.

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// swarmNoticesFor returns queued intent notices addressed to one participant.
func swarmNoticesFor(s *Store, recipient string) []model.Message {
	out := []model.Message{}
	for _, m := range s.PendingCoordinationNotices() {
		if m.ToParticipantID == recipient && m.Kind == model.NoticeKindIntent {
			out = append(out, m)
		}
	}
	return out
}

func intentRecordVersion(t *testing.T, s *Store, id string) uint64 {
	t.Helper()
	db, v := s.ReadView()
	versions, err := s.RecordVersionsAt(v, "intent")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := intentByIDForTest(db, id); !ok {
		t.Fatalf("intent %s not found", id)
	}
	return versions[id]
}

func intentByIDForTest(db DB, id string) (model.Intent, bool) {
	for _, in := range db.Intents {
		if in.ID == id {
			return in, true
		}
	}
	return model.Intent{}, false
}

func TestSwarmIntentClaimReleaseNotifiesSubscriberOnce(t *testing.T) {
	s := openRoutingStore(t)
	target := mustIntent(t, s, model.Intent{Title: "被订阅的意图", Description: "d"})
	waiter := mustIntent(t, s, model.Intent{
		Title:               "订阅者",
		Description:         "d",
		SubscribedIntentIDs: []string{target.ID},
	})
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 0 {
		t.Fatalf("no change was made yet, got notices: %+v", got)
	}
	if _, ok, err := s.ClaimIntentForWork(target.ID, "pt_in_claimant"); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	notices := swarmNoticesFor(s, "pt_"+waiter.ID)
	if len(notices) != 1 {
		t.Fatalf("claim should queue one notice, got %d: %+v", len(notices), notices)
	}
	if notices[0].NoticeIntentID != target.ID || !strings.Contains(notices[0].Text, "认领") {
		t.Fatalf("notice = %+v", notices[0])
	}
	if want := intentRecordVersion(t, s, target.ID); notices[0].NoticeVersion != want {
		t.Fatalf("notice version = %d, want current record version %d", notices[0].NoticeVersion, want)
	}
	// A repeated pass must not add a row: the checkpoint is the de-dupe.
	for i := 0; i < 3; i++ {
		if err := s.RouteSwarmChanges(64); err != nil {
			t.Fatal(err)
		}
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 1 {
		t.Fatalf("repeated pass changed the queue: %+v", got)
	}
	// Release coalesces into the same queued pointer and keeps the newest
	// version; it must not create a second "you were told" row.
	if _, ok, err := s.ReleaseIntentClaim(target.ID, "pt_in_claimant"); err != nil || !ok {
		t.Fatalf("release: ok=%v err=%v", ok, err)
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	notices = swarmNoticesFor(s, "pt_"+waiter.ID)
	if len(notices) != 1 {
		t.Fatalf("release should coalesce, got %d: %+v", len(notices), notices)
	}
	if !strings.Contains(notices[0].Text, "释放") || notices[0].Coalesced != 1 {
		t.Fatalf("coalesced release = %+v", notices[0])
	}
	if want := intentRecordVersion(t, s, target.ID); notices[0].NoticeVersion != want {
		t.Fatalf("coalesced version = %d, want %d", notices[0].NoticeVersion, want)
	}
}

func TestSwarmRegistrationNotifiesDirectionSharingItsSource(t *testing.T) {
	s := openRoutingStore(t)
	producer := mustIntent(t, s, model.Intent{Title: "来源意图", Description: "d"})
	source := addRoutingFact(t, s, model.Fact{IntentID: producer.ID, Kind: "note", Title: "共享线索"})
	waiter := mustIntent(t, s, model.Intent{
		Title:          "相关工作",
		Description:    "d",
		ContextFactIDs: []string{source.ID},
	})
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	registered := mustIntent(t, s, model.Intent{
		Title:       "下一步",
		Description: "从共享线索继续",
		Eval:        "能复现",
		Constraints: "沿用项目约束",
		Sources:     []model.IntentSource{{Kind: model.IntentSourceFact, ID: source.ID}},
		CreatedBy:   "pt_in_remote",
	})
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	notices := swarmNoticesFor(s, "pt_"+waiter.ID)
	if len(notices) != 1 || notices[0].NoticeIntentID != registered.ID {
		t.Fatalf("shared-source registration should notify once: %+v", notices)
	}
	if !strings.Contains(notices[0].Text, "登记") {
		t.Fatalf("notice text = %q", notices[0].Text)
	}
	if got := swarmNoticesFor(s, "pt_"+registered.ID); len(got) != 0 {
		t.Fatalf("the new direction must not be told about its own registration: %+v", got)
	}
}

func TestFactOnlyRouteStaysSilentAboutIntentChanges(t *testing.T) {
	s := openRoutingStore(t)
	target := mustIntent(t, s, model.Intent{Title: "目标", Description: "d"})
	waiter := mustIntent(t, s, model.Intent{
		Title:               "订阅者",
		Description:         "d",
		SubscribedIntentIDs: []string{target.ID},
	})
	if _, ok, err := s.ClaimIntentForWork(target.ID, "pt_"+target.ID); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := s.RouteFactChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 0 {
		t.Fatalf("A-mode routing produced intent notices: %+v", got)
	}
	// The A pass consumed the checkpoint: a project that later enables swarm
	// mode must not replay the intent changes that happened while it was off.
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 0 {
		t.Fatalf("swarm pass replayed changes made while the flag was off: %+v", got)
	}
	// A change made after the switch to the swarm pass is delivered.
	if _, ok, err := s.ReleaseIntentClaim(target.ID, "pt_"+target.ID); err != nil || !ok {
		t.Fatalf("release: ok=%v err=%v", ok, err)
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 1 {
		t.Fatalf("post-switch change = %d notices, want 1", len(got))
	}
}

func TestSwarmQueuePressureDefersOnlyTheFullRecipient(t *testing.T) {
	s := openRoutingStore(t)
	target := mustIntent(t, s, model.Intent{Title: "目标", Description: "d"})
	full := mustIntent(t, s, model.Intent{
		Title:               "满队列",
		Description:         "d",
		SubscribedIntentIDs: []string{target.ID},
	})
	other := mustIntent(t, s, model.Intent{
		Title:               "正常队列",
		Description:         "d",
		SubscribedIntentIDs: []string{target.ID},
	})
	placeholders := fillRecipientQueue(t, s, "pt_"+full.ID, MaxQueuedMessages)
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimIntentForWork(target.ID, "pt_in_claimant"); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+full.ID); len(got) != 0 {
		t.Fatalf("full recipient should be deferred, got %+v", got)
	}
	if got := swarmNoticesFor(s, "pt_"+other.ID); len(got) != 1 {
		t.Fatalf("other recipient should still get its notice, got %+v", got)
	}
	stats := queueStatusFor(t, s, "pt_"+full.ID)
	if !stats.Deferred {
		t.Fatalf("full recipient should record Deferred: %+v", stats)
	}
	// Free the queue by retracting the planted rows. The deferred change is
	// still in the journal; the next pass delivers it.
	for _, id := range placeholders {
		if _, err := s.RetractMessage(id, "pt_flood"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+full.ID); len(got) != 1 {
		t.Fatalf("deferred change should be delivered after space frees, got %+v", got)
	}
}

func TestSwarmPendingNoticeSurvivesRestart(t *testing.T) {
	dir := t.TempDir() + "/ledger.sqlite"
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	target := mustIntent(t, s, model.Intent{Title: "目标", Description: "d"})
	waiter := mustIntent(t, s, model.Intent{
		Title:               "订阅者",
		Description:         "d",
		SubscribedIntentIDs: []string{target.ID},
	})
	if _, ok, err := s.ClaimIntentForWork(target.ID, "pt_in_claimant"); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := s.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(s, "pt_"+waiter.ID); len(got) != 1 {
		t.Fatalf("notice before restart = %d", len(got))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := swarmNoticesFor(reopened, "pt_"+waiter.ID); len(got) != 1 {
		t.Fatalf("queued notice did not survive the restart: %+v", got)
	}
	// A post-restart pass must not duplicate it: the persisted checkpoint moved
	// with the queued row in the same transaction.
	if err := reopened.RouteSwarmChanges(64); err != nil {
		t.Fatal(err)
	}
	if got := swarmNoticesFor(reopened, "pt_"+waiter.ID); len(got) != 1 {
		t.Fatalf("replay duplicated the notice: %+v", got)
	}
}

func TestSwarmClaimedDirectionDispatchesWithTheClaimGeneration(t *testing.T) {
	s := openRoutingStore(t)
	in := mustIntent(t, s, model.Intent{Title: "已认领的下一步", Description: "d"})
	if _, ok, err := s.ClaimIntentForWork(in.ID, "pt_"+in.ID); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatalf("dispatch a claimed direction: %v", err)
	}
	if run.Generation != 1 {
		t.Fatalf("run generation = %d, want the claim's generation 1", run.Generation)
	}
	got, _ := s.GetIntent(in.ID)
	if got.Status != model.StatusRunning || got.ClaimedBy != "local" || got.Attempts != 1 {
		t.Fatalf("dispatched claimed row = %+v", got)
	}
}

func TestSwarmHandoffKeepsSourcesAndProducedFacts(t *testing.T) {
	s := openRoutingStore(t)
	source := addRoutingFact(t, s, model.Fact{IntentID: "in_source", Kind: "note", Title: "来源线索"})
	in := mustIntent(t, s, model.Intent{
		Title:       "交接的下一步",
		Description: "d",
		Eval:        "可验收",
		Constraints: "沿用项目约束",
		Sources:     []model.IntentSource{{Kind: model.IntentSourceFact, ID: source.ID}},
		FromFactIDs: nil,
	})
	output := addRoutingFact(t, s, model.Fact{IntentID: in.ID, Kind: "vuln", Title: "已产出"})
	if _, ok, err := s.ClaimIntentForWork(in.ID, "pt_"+in.ID); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	started, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff: %v", err)
	}
	handed, err := s.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, started.HandoffOperation)
	if err != nil {
		t.Fatalf("save handoff: %v", err)
	}
	if len(handed.Sources) != 1 || handed.Sources[0].ID != source.ID || handed.Eval != "可验收" || handed.Constraints != "沿用项目约束" {
		t.Fatalf("handoff changed the registered basis: %+v", handed)
	}
	if got, ok := s.FactByID(output.ID); !ok || got.IntentID != in.ID {
		t.Fatalf("handoff lost a produced fact: %+v ok=%v", got, ok)
	}
}
