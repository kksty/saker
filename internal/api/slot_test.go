package api

// A participant refused by the concurrency cap is remembered on the direction it
// wanted to start, and told once when a slot opens. The control plane does not
// start anything for it: the notice states the free count and the still-pending
// intents, and the executor decides.
//
// Before this change the 409 was the end of the interaction: the run that ended
// freed a slot and nobody told the participant that had asked for it.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func slotTestServer(t *testing.T, limit int) (*Server, *project.Project, *blockingExec) {
	t.Helper()
	s, p := newBindingServer(t)
	ex := &blockingExec{}
	s.Exec = ex
	s.MaxRuns = limit
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })
	return s, p, ex
}

func holdSlot(t *testing.T, s *Server, p *project.Project) string {
	t.Helper()
	holder, err := p.Store.CreateIntent(model.Intent{Title: "占住槽位的意图"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(holder.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.Lifecycle.RunActive(runID) })
	return runID
}

func TestSlotNoticeNamesTheBlockedIntentAndDoesNotStartIt(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)

	victim, err := p.Store.CreateIntent(model.Intent{Title: "想跑但没空位"})
	if err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "有空位时会通知你") {
		t.Fatalf("blocked run = %d %s, want the cap 409 with the notice half", rec.Code, rec.Body.String())
	}
	got, _ := p.Store.GetIntent(victim.ID)
	if len(got.SlotWaiters) != 1 || got.SlotWaiters[0].ParticipantID != "pt_a" {
		t.Fatalf("slot waiters = %+v, want the requester", got.SlotWaiters)
	}

	posts := installPostRecorder(s)
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, post := range posts.all() {
			if post.ToParticipantID == "pt_a" && strings.Contains(post.Text, victim.ID) &&
				strings.Contains(post.Text, victim.Title) {
				return true
			}
		}
		return false
	})
	// The notice is a fact, not a dispatch: the direction is still pending and
	// no run was started for it.
	after, _ := p.Store.GetIntent(victim.ID)
	if after.Status != model.StatusPending {
		t.Fatalf("notice started or moved the intent: %+v", after)
	}
	for _, run := range p.Store.Runs() {
		if run.IntentID == victim.ID {
			t.Fatalf("the control plane started the blocked intent: %+v", run)
		}
	}
	if len(after.SlotWaiters) != 0 {
		t.Fatalf("notified request was kept: %+v", after.SlotWaiters)
	}
}

func TestOneSlotNoticeListsAllBlockedIntentsForTheRequester(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)

	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	var victims []model.Intent
	for i := 0; i < 2; i++ {
		in, err := p.Store.CreateIntent(model.Intent{Title: "阻断的意图"})
		if err != nil {
			t.Fatal(err)
		}
		if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/run", nil); rec.Code != http.StatusConflict {
			t.Fatalf("blocked run %d = %d", i, rec.Code)
		}
		victims = append(victims, in)
	}
	posts := installPostRecorder(s)
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, post := range posts.all() {
			if post.ToParticipantID == "pt_a" {
				return true
			}
		}
		return false
	})
	time.Sleep(100 * time.Millisecond)
	mine := 0
	for _, post := range posts.all() {
		if post.ToParticipantID != "pt_a" {
			continue
		}
		mine++
		for _, victim := range victims {
			if !strings.Contains(post.Text, victim.ID) || !strings.Contains(post.Text, victim.Title) {
				t.Fatalf("one notice does not list %s: %s", victim.ID, post.Text)
			}
		}
	}
	if mine != 1 {
		t.Fatalf("notices to pt_a = %d, want one", mine)
	}
}

func TestNoSlotNoticeForAnIntentParkedBeforeTheSlotOpens(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)

	victim, err := p.Store.CreateIntent(model.Intent{Title: "被同伴停放的意图"})
	if err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d", rec.Code)
	}
	if _, err := s.ParkIntent(victim.ID, "同伴决定不跑了"); err != nil {
		t.Fatal(err)
	}
	posts := installPostRecorder(s)
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, _ := p.Store.GetIntent(victim.ID)
		return got.Status == model.StatusParked
	})
	time.Sleep(200 * time.Millisecond)
	for _, post := range posts.all() {
		if post.ToParticipantID == "pt_a" {
			t.Fatalf("parked intent was still announced: %s", post.Text)
		}
	}
}

func TestSlotNoticeFollowsTheRequesterNotTheLiveRun(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)

	victim, err := p.Store.CreateIntent(model.Intent{Title: "请求者的 run 已结束"})
	if err != nil {
		t.Fatal(err)
	}
	// The identity names a run that is not live: the notice goes to the
	// participant address, so its next task book reads it from IOA.
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_finished"}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d", rec.Code)
	}
	posts := installPostRecorder(s)
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, post := range posts.all() {
			if post.ToParticipantID == "pt_a" {
				return true
			}
		}
		return false
	})
}

func TestRegistrationRecordsASlotRequestWhenTheCapIsFull(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holdSlot(t, s, p)

	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents", map[string]any{"title": "登记时就满了"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("registration = %d %s", rec.Code, rec.Body.String())
	}
	var registered model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &registered); err != nil {
		t.Fatal(err)
	}
	// The 201 body is the row before the slot request was added; the stored row
	// carries it.
	stored, _ := p.Store.GetIntent(registered.ID)
	if len(stored.SlotWaiters) != 1 || stored.SlotWaiters[0].ParticipantID != "pt_a" {
		t.Fatalf("registration waiters = %+v", stored.SlotWaiters)
	}
}

func TestUncappedStartRecordsNoSlotRequest(t *testing.T) {
	s, p, _ := slotTestServer(t, 0)
	in, err := p.Store.CreateIntent(model.Intent{Title: "不限时直接起跑"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.Lifecycle.RunActive(runID) })
	got, _ := p.Store.GetIntent(in.ID)
	if len(got.SlotWaiters) != 0 {
		t.Fatalf("uncapped start recorded a waiter: %+v", got.SlotWaiters)
	}
	s.NotifySlotWaiters()
}

func TestRaisingTheCapNotifiesWaiters(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holdSlot(t, s, p)

	victim, err := p.Store.CreateIntent(model.Intent{Title: "等上限调大"})
	if err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d", rec.Code)
	}
	posts := installPostRecorder(s)
	s.MaxRuns = 2
	s.NotifySlotWaiters()
	waitFor(t, 5*time.Second, func() bool {
		for _, post := range posts.all() {
			if post.ToParticipantID == "pt_a" && strings.Contains(post.Text, victim.ID) {
				return true
			}
		}
		return false
	})
}
