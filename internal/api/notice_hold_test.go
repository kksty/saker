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

// factNoticesTo counts the mechanical fact notices the transport carried to one
// recipient.
func factNoticesTo(posts []PostMessageRequest, to string) []PostMessageRequest {
	var out []PostMessageRequest
	for _, post := range posts {
		if post.ToParticipantID == to && post.Kind == model.NoticeKindFact {
			out = append(out, post)
		}
	}
	return out
}

// startWatch runs the watchdog loop. stop cancels its context; the returned
// channel closes when Watch has fully returned, so a test can run its own
// routing pass afterwards without interleaving with the loop's.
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

// A run whose subagent is still working is held back from shared-discovery
// notices, and the end of that subagent's turn is what releases them — not the
// watchdog's next pass, up to thirty seconds later. The executor turns to its
// report at once; by the next pass it may already have finished the turn the
// report started, and the notices would then wake it a second time for a model
// call that only reads pointers (2026-12-11: two such wake-ups of a waiting
// executor).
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

	// The subagent starts working: from here the run's changes are held.
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	addFact("同伴的发现")
	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("a waiting run was sent %+v, want its notices held until the subagent ends", got)
	}

	// Its turn ends: what the run was owed is released on the spot — the signal
	// rides the watchdog loop (startWatch), not a goroutine of its own. The
	// startup sweep runs FIRST (its completion shows in watchPulse), so the
	// delivery below can only be the release signal: the sweep already looked
	// while the run was waiting, and the next tick would be thirty seconds out.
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
	// Stop the loop before the manual pass so the two cannot interleave: two
	// overlapping passes would plan the same notices twice (the checkpoint only
	// moves at commit time).
	stopWatch(t, stopWatchLoop, watchDone)

	// Nothing else is owed: another pass finds nothing left.
	s.routeAndDeliver()
	if got := factNoticesTo(posts.all(), to); len(got) != 1 {
		t.Fatalf("the run received %+v, want the one change it was owed", got)
	}
}

// A burst of releases must not stack one delivery pass per transition. Two
// active→non-active transitions while nobody is watching leave one pending
// signal; the watchdog's first pass delivers the whole backlog once (the
// checkpoint has not moved, so a second pass has nothing new). The regression
// this pins fired a goroutine per release: two passes planned the same notices
// concurrently — the commit only moves the checkpoint after both writes — and
// the recipient was woken twice for the same change.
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

	// Two releases in a row (with the run back to waiting in between): both
	// signal, neither delivers, and nothing runs without the watchdog.
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	// An unowned goroutine (the retired behavior) delivers within milliseconds
	// of the release; give it that chance before asserting it did not happen.
	time.Sleep(200 * time.Millisecond)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("releases without a watchdog delivered %+v", got)
	}

	// The watchdog's startup pass covers the whole backlog exactly once.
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

// The release signal must not deliver anything once the watchdog is gone. The
// retired `go s.routeAndDeliver()` fired an unowned goroutine that outlived the
// Server and wrote its checkpoint after the store closed (整包回归里的
// 「关联通知检查点写入失败：sql: database is closed」) — a release now only fills
// the capacity-one signal slot, and with no Watch loop running nothing is
// delivered and nothing writes.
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

	// The run is waiting on a working subagent, so the watchdog's own startup
	// pass holds the notices. It stops before the release: whatever it did, it
	// is fully gone afterwards.
	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnStart, SessionActivity: executor.SessionActivityActive})
	stopWatchLoop, watchDone := startWatch(t, s)
	stopWatch(t, stopWatchLoop, watchDone)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("the startup pass delivered %+v while the run was waiting", got)
	}

	s.noteSessionActivity(run.ID, executor.Event{Kind: executor.KindTurnEnd, SessionActivity: executor.SessionActivityEnded})
	// The retired goroutine would have delivered here; nothing else consumes the
	// signal, so nothing may write after the loop returned.
	time.Sleep(200 * time.Millisecond)
	if got := factNoticesTo(posts.all(), to); len(got) != 0 {
		t.Fatalf("a release without a watchdog delivered %+v", got)
	}
}
