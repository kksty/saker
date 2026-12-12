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
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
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

// slotNotices counts the IOA writes addressed to one participant.
func slotNotices(posts *postRecorder, participant string) int {
	n := 0
	for _, post := range posts.all() {
		if post.ToParticipantID == participant {
			n++
		}
	}
	return n
}

// clearSlotWaiters waits until the direction has no recorded request left.
func clearSlotWaiters(t *testing.T, st *store.Store, intentID string) {
	t.Helper()
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(intentID)
		return ok && len(got.SlotWaiters) == 0
	}, func() string {
		got, _ := st.GetIntent(intentID)
		return fmt.Sprintf("waiters=%+v", got.SlotWaiters)
	})
}

// A second blockage with the same shape must not reuse the first notice's event
// id. The request is recorded again after the first notice cleared it, so the
// same participant, intents, free count and limit produce the same id; before
// this fix the projection folded the second notice as a replay (same title) or
// answered 409 (changed title), and the request was cleared or stranded.
// Boundary: only a retry of the same recorded refusal keeps the id, which is
// what stops one failed write from sending twice.
func TestSlotNoticeAfterTheQueueEmptiesIsNotFolded(t *testing.T) {
	for _, tc := range []struct {
		name    string
		retitle string
	}{
		{name: "标题不变"},
		{name: "标题变了", retitle: "改过标题的意图"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, _ := slotTestServer(t, 1)
			// Installed before the first notice: the replay path needs the
			// projection to still hold that write for the fold to happen.
			posts := installPostRecorder(s)
			holderRun := holdSlot(t, s, p)
			victim, err := p.Store.CreateIntent(model.Intent{Title: "反复被挡的意图"})
			if err != nil {
				t.Fatal(err)
			}
			id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
			blocked := func(step string) {
				t.Helper()
				if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
					t.Fatalf("%s = %d %s", step, rec.Code, rec.Body.String())
				}
			}

			blocked("首次被挡")
			if err := s.CancelRun(holderRun); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
			firstID := posts.last().EventID
			clearSlotWaiters(t, p.Store, victim.ID)

			// The freed slot has to read as free before the second holder can
			// take it; the canceled run settles after its notice.
			waitFor(t, 5*time.Second, func() bool { return s.runningIntentCount() == 0 })
			secondHolder := holdSlot(t, s, p)
			if tc.retitle != "" {
				if _, err := p.Store.UpdateIntent(victim.ID, func(i *model.Intent) { i.Title = tc.retitle }); err != nil {
					t.Fatal(err)
				}
			}
			blocked("再次被挡")
			if err := s.CancelRun(secondHolder); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 2 })
			all := posts.all()
			if all[1].EventID == firstID {
				t.Fatalf("second notice reused event id %q, so it was folded", firstID)
			}
			clearSlotWaiters(t, p.Store, victim.ID)
		})
	}
}

// A failed write keeps the request, and the retry from the same batch writes one
// record: the stable id folds it if the first write did land after all.
func TestSlotNoticeRetryAfterAFailedWriteSendsOneRecord(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	posts := installPostRecorder(s)
	holderRun := holdSlot(t, s, p)
	victim, err := p.Store.CreateIntent(model.Intent{Title: "写入失败的意图"})
	if err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d", rec.Code)
	}
	posts.fail(errors.New("IOA 不可用"))
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	if !s.WaitIdle(5 * time.Second) {
		t.Fatal("holder did not finish")
	}
	if got, _ := p.Store.GetIntent(victim.ID); len(got.SlotWaiters) != 1 {
		t.Fatalf("a failed notice dropped the request: %+v", got.SlotWaiters)
	}
	posts.fail(nil)
	s.NotifySlotWaiters()
	waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
	// A third pass over the same batch must not send again.
	s.NotifySlotWaiters()
	if got := slotNotices(posts, "pt_a"); got != 1 {
		t.Fatalf("the retried batch sent %d notices, want 1", got)
	}
}

// The capacity read and the recorded request are two writes. If the holder
// finishes in between, finish's notify cannot see a row that does not exist
// yet; a free slot plus a recorded request then had no trigger at all until the
// next run ended or a cap changed. The fix asks again after recording; the seam
// holds the interleaving still.
func TestSlotRequestRecordedAfterTheHoldersFinishStillNotifies(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	posts := installPostRecorder(s)
	holderRun := holdSlot(t, s, p)
	victim, err := p.Store.CreateIntent(model.Intent{Title: "记录落地时空位已出现"})
	if err != nil {
		t.Fatal(err)
	}
	previous := slotRefusalGap
	defer func() { slotRefusalGap = previous }()
	slotRefusalGap = func() {
		slotRefusalGap = func() {}
		if err := s.CancelRun(holderRun); err != nil {
			t.Errorf("cancel holder: %v", err)
			return
		}
		// WaitIdle returns after finish (including its notify) has returned.
		if !s.WaitIdle(5 * time.Second) {
			t.Error("holder did not finish inside the gap")
		}
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
	clearSlotWaiters(t, p.Store, victim.ID)
}

// A restart keeps slot requests on their rows, but a run end or a cap change is
// the only other trigger: without the startup pass an idle project with a free
// slot never answered them. No room means no notice; no cap at all means the
// request is answerable too, and the notice says the project is uncapped.
func TestRecoverNotifiesPersistedSlotRequests(t *testing.T) {
	for _, tc := range []struct {
		name        string
		full        bool
		uncapped    bool
		wantNotices int
	}{
		{name: "有空位", wantNotices: 1},
		{name: "没有空位", full: true, wantNotices: 0},
		{name: "不限并发", uncapped: true, wantNotices: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "ledger.json")
			st, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			in, err := st.CreateIntent(model.Intent{Title: "重启前等空位"})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a", At: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			st, err = store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { st.Close() })
			persisted, ok := st.GetIntent(in.ID)
			if !ok || len(persisted.SlotWaiters) != 1 {
				t.Fatalf("request did not survive the restart: %+v", persisted.SlotWaiters)
			}

			s := New(st, nil, dir, filepath.Join(dir, "cases"))
			// Paused: the scheduler must not start the direction and change the
			// reading this test is about.
			s.SetPaused(true)
			switch {
			case tc.full:
				s.MaxWorkers = 1
				s.GlobalRunning = func() int { return 1 }
			case tc.uncapped:
				// No cap at all: the operator removed the last one.
			default:
				s.MaxRuns = 1
			}
			posts := installPostRecorder(s)
			if _, err := s.Recover(); err != nil {
				t.Fatal(err)
			}
			if got := slotNotices(posts, "pt_a"); got != tc.wantNotices {
				t.Fatalf("notices after recovery = %d, want %d: %+v", got, tc.wantNotices, posts.all())
			}
			if tc.uncapped {
				if text := posts.last().Text; !strings.Contains(text, "不限并发") {
					t.Fatalf("uncapped notice = %q, want it to say the project has no cap", text)
				}
			}
			if tc.wantNotices == 0 {
				if got, _ := st.GetIntent(in.ID); len(got.SlotWaiters) != 1 {
					t.Fatalf("a full project dropped the request: %+v", got.SlotWaiters)
				}
				return
			}
			clearSlotWaiters(t, st, in.ID)
		})
	}
}

// occupySlot starts one direction and waits for its run, so the project cap is
// genuinely full for the next start.
func occupySlot(t *testing.T, s *Server) string {
	t.Helper()
	holder, err := s.Store.CreateIntent(model.Intent{Title: "占住槽位"})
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

// Removing the last cap answers the recorded requests: the refusal promised a
// notice, and no free/limit pair is left to print. Before this fix slotOpen said
// "nothing to send" forever and the rows stayed. An uncapped project with no
// requests must not write anything: every run end reaches this path.
func TestUncappedProjectAnswersRecordedRequests(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	posts := installPostRecorder(s)
	holdSlot(t, s, p)
	victim, err := p.Store.CreateIntent(model.Intent{Title: "等空位或被取消上限"})
	if err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run = %d", rec.Code)
	}
	s.MaxRuns = 0 // the operator removes the last cap
	s.NotifySlotWaiters()
	if got := slotNotices(posts, "pt_a"); got != 1 {
		t.Fatalf("uncapped project sent %d notices, want 1", got)
	}
	if text := posts.last().Text; !strings.Contains(text, "不限并发") {
		t.Fatalf("uncapped notice = %q, want it to say the cap is gone", text)
	}
	clearSlotWaiters(t, p.Store, victim.ID)

	before := len(posts.all())
	s.NotifySlotWaiters()
	if got := len(posts.all()); got != before {
		t.Fatalf("an uncapped project with no requests wrote %d notices", got-before)
	}
}

// A retry refused by the cap is the same promise as /run: the requester is told
// when a slot opens. Before this fix retry did not record the request at all,
// and the resume branch hid the CapacityError inside a retryError, so even the
// recognition was impossible.
func TestRetryRefusedByTheCapRecordsAndNotifies(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprintf("resume=%v", resume), func(t *testing.T) {
			s, _, in, _ := failedRetryServer(t, resume)
			s.MaxRuns = 1
			holderRun := occupySlot(t, s)
			posts := installPostRecorder(s)
			id := collab.Identity{ProjectID: "p", ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
			rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/retry",
				map[string]any{"note": "再试一次", "resume": resume})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "有空位时会通知你") {
				t.Fatalf("retry under a full cap = %d %s, want the cap 409 with the notice half", rec.Code, rec.Body.String())
			}
			got, _ := s.Store.GetIntent(in.ID)
			if len(got.SlotWaiters) != 1 || got.SlotWaiters[0].ParticipantID != "pt_a" {
				t.Fatalf("retry refusal recorded no request: %+v", got.SlotWaiters)
			}
			if err := s.CancelRun(holderRun); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
			clearSlotWaiters(t, s.Store, in.ID)
		})
	}
}

// continue refuses a done direction by moving it to pending for the claim and
// restoring done when the start is refused. The request must survive that
// restore, and the notice must say the direction is finished and can be
// continued.
func TestContinueRefusedByTheCapKeepsDoneAndNotifies(t *testing.T) {
	s, _, in, run := failedRetryServer(t, true)
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.StoppedReason = model.StatusDone, ""
	}); err != nil {
		t.Fatal(err)
	}
	s.MaxRuns = 1
	holderRun := occupySlot(t, s)
	posts := installPostRecorder(s)
	id := collab.Identity{ProjectID: "p", ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/continue",
		map[string]any{"note": "接着跑"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "续跑未能启动") {
		t.Fatalf("continue under a full cap = %d %s", rec.Code, rec.Body.String())
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone {
		t.Fatalf("a refused continue left the direction as %s, want done", got.Status)
	}
	if len(got.SlotWaiters) != 1 {
		t.Fatalf("continue refusal recorded no request: %+v", got.SlotWaiters)
	}
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
	text := posts.last().Text
	if !strings.Contains(text, "已结束") || !strings.Contains(text, "continue") {
		t.Fatalf("notice for a done direction = %q, want the finished state and continue", text)
	}
	// retry accepts only pending / parked: promising it for a done direction
	// sends the reader into a refusal.
	if strings.Contains(text, "retry") {
		t.Fatalf("notice for a done direction offers retry: %q", text)
	}
	clearSlotWaiters(t, s.Store, in.ID)
}

// A parked direction can carry a request only from a refused retry, run or
// continue: claiming, parking and settling clear their own. The notice says the
// direction is parked, not that it is queued.
func TestParkedDirectionIsNotifiedAsParked(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)
	victim, err := p.Store.CreateIntent(model.Intent{Title: "停放的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ParkIntent(victim.ID, "先不做"); err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+victim.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("blocked run on a parked direction = %d %s", rec.Code, rec.Body.String())
	}
	posts := installPostRecorder(s)
	if err := s.CancelRun(holderRun); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return slotNotices(posts, "pt_a") == 1 })
	text := posts.last().Text
	if !strings.Contains(text, "仍是停放") || !strings.Contains(text, "retry 或 continue") {
		t.Fatalf("notice for a parked direction = %q, want the park state and the next step", text)
	}
	clearSlotWaiters(t, p.Store, victim.ID)
}

// The state check comes before the cap check: a running direction answers "已在
// 运行", and the refusal must not be recorded as a slot request on a direction
// that is not waiting for anything.
func TestRunningDirectionRefusalIsNotACapacityRefusal(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	holderRun := holdSlot(t, s, p)
	holder, ok := s.Store.GetRun(holderRun)
	if !ok {
		t.Fatal("holder run missing")
	}
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+holder.IntentID+"/run", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已在运行") {
		t.Fatalf("run on a running direction = %d %s, want 409 已在运行", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "并发已到上限") {
		t.Fatalf("a running direction was refused as a capacity error: %s", rec.Body.String())
	}
	if got, _ := p.Store.GetIntent(holder.IntentID); len(got.SlotWaiters) != 0 {
		t.Fatalf("a running direction recorded a slot request: %+v", got.SlotWaiters)
	}
}

// A retry of the same refusal keeps its event id. If the earlier notice is
// already in IOA with another body (the title changed), sendOutgoing answers
// ErrIdempotencyConflict — that is delivered, not a failure: the request is
// cleared and nothing is logged as a failed write.
func TestSlotNoticeConflictMeansDelivered(t *testing.T) {
	s, p, _ := slotTestServer(t, 1)
	posts := installPostRecorder(s)
	victim, err := p.Store.CreateIntent(model.Intent{Title: "旧标题"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if err := p.Store.AddSlotWaiter(victim.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a", At: at}); err != nil {
		t.Fatal(err)
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	posts.seed(NativeMessage{
		IOAMessageID: "ioa-old", EventID: "slot:pt_a:" + victim.ID + ":1:1:" + stamp,
		From: model.NoticeSenderID, To: "pt_a", Kind: model.NoticeKindSlot,
		Text: "并发空位：旧标题的那条通知",
	})
	if _, err := p.Store.UpdateIntent(victim.ID, func(i *model.Intent) { i.Title = "改过的标题" }); err != nil {
		t.Fatal(err)
	}
	s.NotifySlotWaiters()
	if got := len(posts.all()); got != 0 {
		t.Fatalf("the conflicting round wrote %d new notices", got)
	}
	if got, _ := p.Store.GetIntent(victim.ID); len(got.SlotWaiters) != 0 {
		t.Fatalf("a delivered notice kept the request: %+v", got.SlotWaiters)
	}
}
