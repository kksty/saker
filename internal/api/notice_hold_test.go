package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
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
