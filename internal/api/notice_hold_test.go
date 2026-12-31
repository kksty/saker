package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func factNoticesTo(posts []PostMessageRequest, to string) []PostMessageRequest {
	var out []PostMessageRequest
	for _, post := range posts {
		if post.ToParticipantID == to && post.Kind == model.NoticeKindFact {
			out = append(out, post)
		}
	}
	return out
}

func startWatch(t *testing.T, s *Server) (stop func(), done chan struct{}) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() {
		defer close(done)
		s.Watch(ctx)
	}()
	t.Cleanup(stop)
	return stop, done
}

func stopWatch(t *testing.T, stop func(), done chan struct{}) {
	t.Helper()
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog loop did not stop")
	}
}

func TestSubagentTurnEndReleasesTheFactNoticesHeldForTheRun(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	s.Collab = collab.NewRegistry(time.Hour)

	author, err := p.Store.CreateIntent(model.Intent{Title: "写事实的"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := p.Store.CreateIntent(model.Intent{Title: "等子会话的", InterestEntityRefs: []string{"host:a"}})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(waiting.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	to := collab.ParticipantID(waiting.ID)
	addFact := func(title string) {
		t.Helper()
		if _, err := p.Store.AddFact(model.Fact{IntentID: author.ID, Kind: "host", Title: title, EntityRef: "host:a"}); err != nil {
			t.Fatal(err)
		}
	}

	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	addFact("同伴的发现")
	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("a waiting run was sent %+v, want its notices held until the subagent ends", got)
	}

	stopWatchLoop, watchDone := startWatch(t, s)
	waitFor(t, 5*time.Second, func() bool {
		pulse := s.watchPulse.Load()
		return pulse != nil && !pulse.completed.IsZero()
	})
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("the startup sweep delivered %+v while the run was waiting", got)
	}
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	waitFor(t, 5*time.Second, func() bool {
		return len(factNoticesTo(posts.all(), to)) == 1
	})
	got := factNoticesTo(posts.all(), to)
	if !strings.Contains(got[0].Text, "共享发现变化") || got[0].From != model.NoticeSenderID {
		t.Fatalf("released notice = %+v, want the mechanical pointer from the notice sender", got[0])
	}
	stopWatch(t, stopWatchLoop, watchDone)

	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 1 {
		t.Fatalf("the run received %+v, want the one change it was owed", got)
	}
}

func TestManyHeldFactNoticesReleaseAsOneSummaryPerRecipient(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	author, err := p.Store.CreateIntent(model.Intent{Title: "写事实的"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := p.Store.CreateIntent(model.Intent{Title: "等子会话的", InterestEntityRefs: []string{"host:burst"}})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(waiting.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	to := collab.ParticipantID(waiting.ID)
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	for i := 0; i < 20; i++ {
		if _, err := p.Store.AddFact(model.Fact{
			IntentID: author.ID, Kind: "host", Title: fmt.Sprintf("发现 %02d", i), EntityRef: "host:burst",
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("held facts were delivered early: %d", len(got))
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) { r.SessionActivity = executor.SessionActivityEnded }); err != nil {
		t.Fatal(err)
	}
	s.routeAndDeliver()
	got := factNoticesTo(posts.all(), to)
	if len(got) != 1 {
		t.Fatalf("released 20 changes as %d live notices, want one bounded summary", len(got))
	}
	if !strings.Contains(got[0].Text, "20 条事实") || !strings.Contains(got[0].Text, "记录版本 v1") {
		t.Fatalf("summary does not cover the released changes:\n%s", got[0].Text)
	}
}

func TestNoticeIdentityDistinguishesRevisionsAndRecipientsOfTheSameFact(t *testing.T) {
	notice := func(to string, version uint64) outgoingMessage {
		return combinedFactNotice(to, []store.FactNotice{{To: to, FactID: "f_a", Version: version, Operation: "update"}})
	}
	first, next := notice("pt_in_a", 1), notice("pt_in_a", 2)
	if first.EventID == next.EventID || next.EventID == notice("pt_in_b", 2).EventID ||
		next.EventID != notice("pt_in_a", 2).EventID || !strings.Contains(next.Text, "f_a 记录版本 v2") {
		t.Fatalf("unexpected notice identities or version: %+v, %+v", first, next)
	}
}

func TestOnlyUnsentFactsAreReaggregatedAfterAPartialDelivery(t *testing.T) {
	s, _ := newBindingServer(t)
	first := store.FactNotice{To: "pt_in_a", FactID: "f1", Version: 1, Operation: "create"}
	second := store.FactNotice{To: "pt_in_a", FactID: "f2", Version: 1, Operation: "create"}
	if err := s.Store.MarkFactNoticesSent("pt_in_a", []store.FactNotice{first}); err != nil {
		t.Fatal(err)
	}
	group := s.Store.UnsentFactNotices("pt_in_a", []store.FactNotice{first, second})
	if len(group) != 1 || group[0].FactID != "f2" {
		t.Fatalf("retry group = %+v, want only the not-yet-delivered fact", group)
	}
	if err := s.Store.MarkFactNoticesSent("pt_in_a", group); err != nil {
		t.Fatal(err)
	}
	if left := s.Store.UnsentFactNotices("pt_in_a", []store.FactNotice{first, second}); len(left) != 0 {
		t.Fatalf("Facts already delivered in the partial batch were selected again: %+v", left)
	}
	if err := s.Store.ClearFactNoticesSent([]string{"pt_in_a"}); err != nil {
		t.Fatal(err)
	}
	if left := s.Store.UnsentFactNotices("pt_in_a", []store.FactNotice{first, second}); len(left) != 2 {
		t.Fatalf("after a committed checkpoint all new notices should be eligible: %+v", left)
	}
}

func TestConsecutiveReleasesDeliverOnce(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	s.Collab = collab.NewRegistry(time.Hour)

	author, err := p.Store.CreateIntent(model.Intent{Title: "写事实的"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := p.Store.CreateIntent(model.Intent{Title: "等子会话的", InterestEntityRefs: []string{"host:a"}})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(waiting.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	to := collab.ParticipantID(waiting.ID)
	if _, err := p.Store.AddFact(model.Fact{IntentID: author.ID, Kind: "host", Title: "同伴的发现", EntityRef: "host:a"}); err != nil {
		t.Fatal(err)
	}

	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	time.Sleep(200 * time.Millisecond)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("releases without a watchdog delivered %+v", got)
	}

	stopWatchLoop, watchDone := startWatch(t, s)
	waitFor(t, 5*time.Second, func() bool {
		return len(factNoticesTo(posts.all(), to)) == 1
	})
	stopWatch(t, stopWatchLoop, watchDone)
	if got := factNoticesTo(posts.all(), to); len(got) != 1 {
		t.Fatalf("the run received %+v, want one delivery for both releases", got)
	}
	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 1 {
		t.Fatalf("a pass after delivery found more to send: %+v", got)
	}
}

func TestReleaseWithoutTheWatchdogDoesNotDeliver(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	s.Collab = collab.NewRegistry(time.Hour)

	author, err := p.Store.CreateIntent(model.Intent{Title: "写事实的"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := p.Store.CreateIntent(model.Intent{Title: "等子会话的", InterestEntityRefs: []string{"host:a"}})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := p.Store.StartIntentRun(waiting.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	to := collab.ParticipantID(waiting.ID)
	if _, err := p.Store.AddFact(model.Fact{IntentID: author.ID, Kind: "host", Title: "同伴的发现", EntityRef: "host:a"}); err != nil {
		t.Fatal(err)
	}

	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	stopWatchLoop, watchDone := startWatch(t, s)
	stopWatch(t, stopWatchLoop, watchDone)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("the startup pass delivered %+v while the run was waiting", got)
	}

	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	time.Sleep(200 * time.Millisecond)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("a release without a watchdog delivered %+v", got)
	}
}

func TestFactNoticesWaitForBatchInsteadOfOnePerDeclaration(t *testing.T) {
	f := newDeclarationFixture(t)
	recipient, err := f.server.Store.CreateIntent(model.Intent{
		Title: "等突发发现", InterestEntityRefs: []string{"host:burst"},
	})
	if err != nil {
		t.Fatal(err)
	}
	posts := installPostRecorder(f.server)
	to := collab.ParticipantID(recipient.ID)
	for i := 0; i < 3; i++ {
		f.declare(t, map[string]any{
			"declaration_id": fmt.Sprintf("burst-%d", i),
			"kind":           "note",
			"title":          fmt.Sprintf("突发发现 %d", i),
			"entity_ref":     "host:burst",
		})
	}
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("each declaration emitted its own notice: %d", len(got))
	}
	f.server.routeAndDeliver()
	got := factNoticesTo(posts.all(), to)
	if len(got) != 1 {
		t.Fatalf("one batch emitted %d notices, want one", len(got))
	}
	if !strings.Contains(got[0].Text, "3 条事实") {
		t.Fatalf("batch notice does not cover the three facts:\n%s", got[0].Text)
	}
}

func TestLiveDeclarationsBatchTheirFactNotices(t *testing.T) {
	s, st, work, author, run := newLiveDeclarationServer(t)
	recipient, err := st.CreateIntent(model.Intent{
		Title: "等实时发现", InterestEntityRefs: []string{"host:live"},
	})
	if err != nil {
		t.Fatal(err)
	}
	posts := installPostRecorder(s)
	to := collab.ParticipantID(recipient.ID)
	for i := 0; i < 3; i++ {
		appendHandoff(t, work, fmt.Sprintf(
			`{"kind":"note","title":"实时发现 %d","declaration_id":"live-%d","entity_ref":"host:live"}`, i, i))
	}
	if _, err := s.readLiveDeclarations(author.ID, work, run.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("the live batch emitted %d notices before the next route", len(got))
	}
	s.routeAndDeliver()
	got := factNoticesTo(posts.all(), to)
	if len(got) != 1 {
		t.Fatalf("the live batch emitted %d notices, want one", len(got))
	}
	if !strings.Contains(got[0].Text, "3 条事实") {
		t.Fatalf("live batch notice does not cover the three facts:\n%s", got[0].Text)
	}
}
