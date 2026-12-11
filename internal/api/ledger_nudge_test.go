package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func nudgeTime(t time.Time) *time.Time { return &t }

// A run with confirmed observations but no new fact for a long time gets one
// non-interrupting hint, not a cancel. This is the b-02 failure in miniature:
// the ledger held no record of the run for 2.5 hours, then one batch of five
// arrived at 19:28 with backfilled observation times. The platform never asked
// for the observations while there was still time to write them; the idle
// reaper only fires after the whole idle timeout and kills the turn.
//
// Boundary: the hint is a notice (Interrupt=false), it never changes the run or
// intent status, and a stretch earns only one. A fact written after it re-arms
// the comparison, so a new dry stretch can earn one more.
func TestUnledgeredObservationsGetOneNonInterruptingHint(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, err := st.CreateIntent(model.Intent{Title: "长跑目标"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// First observation 20 minutes ago, run started 40 minutes ago: long enough
	// to ask, not long enough for the 30m idle reaper to be the only voice.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.StartedAt = now.Add(-40 * time.Minute)
		r.ObservedResults = 3
		r.FirstObservationAt = nudgeTime(now.Add(-20 * time.Minute))
	}); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.IdleTimeout = 30 * time.Minute
	posts := installPostRecorder(s)

	s.nudgeUnledgeredObservations(now)
	all := posts.all()
	if len(all) != 1 {
		t.Fatalf("hints = %d, want exactly one for the unledgered stretch", len(all))
	}
	post := all[0]
	if post.ToParticipantID != collab.ParticipantID(in.ID) || post.From != model.NoticeSenderID ||
		post.Kind != "notice" || post.Interrupt {
		t.Fatalf("hint envelope = %+v, want a non-interrupting ledger notice", post)
	}
	for _, want := range []string{"先把已确认观察落账", "共享记忆", "note + entity_ref + tags"} {
		if !strings.Contains(post.Text, want) {
			t.Fatalf("hint does not state %q: %s", want, post.Text)
		}
	}
	got, ok := st.GetRun(run.ID)
	if !ok || got.LedgerNudgeAt == nil {
		t.Fatalf("hint was not recorded on the run: %+v", got)
	}
	if got.Status != model.RunRunning {
		t.Fatalf("the hint changed the run status to %q", got.Status)
	}
	if after, _ := st.GetIntent(in.ID); after.Status != model.StatusRunning {
		t.Fatalf("the hint changed the intent status to %q", after.Status)
	}
	// The same stretch never asks twice.
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 1 {
		t.Fatalf("the same stretch got a second hint: %d posts", len(posts.all()))
	}

	// A fact written after the hint moves the clock; once that new stretch is
	// also old, it earns its own hint.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.LedgerNudgeAt = nudgeTime(now.Add(-20 * time.Minute))
		r.LastFactAt = nudgeTime(now.Add(-16 * time.Minute))
	}); err != nil {
		t.Fatal(err)
	}
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 2 {
		t.Fatalf("a fact after the hint did not re-arm the next stretch: %d posts", len(posts.all()))
	}
}

// The hint stays silent while the run has nothing confirmed or a fresh fact.
// Boundary: ObservedResults is the "it saw something" signal; without it a
// long thinking run with no tool result is not asked to invent a fact, and a
// recently written fact is already the shared memory the hint asks for.
func TestLedgerHintNeedsConfirmedObservationAndAStaleFact(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, err := st.CreateIntent(model.Intent{Title: "还在思考"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.StartedAt = now.Add(-40 * time.Minute)
	}); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.IdleTimeout = 30 * time.Minute
	posts := installPostRecorder(s)

	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 0 {
		t.Fatal("a run with no confirmed observation was asked to ledger one")
	}

	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.ObservedResults = 1
		r.FirstObservationAt = nudgeTime(now.Add(-20 * time.Minute))
		r.LastFactAt = nudgeTime(now.Add(-1 * time.Minute))
	}); err != nil {
		t.Fatal(err)
	}
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 0 {
		t.Fatal("a run that just wrote a fact was asked to ledger again")
	}
}

// A parent held on a running child is not asked to ledger. r_ubdgfto
// (2026-12-11): the executor had given its final response and the harness was
// waiting for its subagent when the hint arrived 15 minutes after the last
// fact. The observations without a fact were the child's, which report through
// the parent; the turn the hint cost restated the closeout and changed nothing.
//
// Boundary: the hold is the idle reaper's own rule and reads the same field, so
// "unknown" is not activity and still gets the hint; and the hint is delayed,
// not dropped — the clock keeps running and the first tick after the child's
// turn closes asks.
func TestLedgerHintWaitsWhileAChildSessionIsOpen(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, err := st.CreateIntent(model.Intent{Title: "等子会话回报"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.StartedAt = now.Add(-40 * time.Minute)
		r.ObservedResults = 3
		r.FirstObservationAt = nudgeTime(now.Add(-20 * time.Minute))
		r.SessionActivity = executor.SessionActivityActive
	}); err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.IdleTimeout = 30 * time.Minute
	posts := installPostRecorder(s)

	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 0 {
		t.Fatalf("a parent held on an open child turn was asked to ledger: %+v", posts.all()[0])
	}
	if got, _ := st.GetRun(run.ID); got.LedgerNudgeAt != nil {
		t.Fatalf("a held hint was marked as sent: %+v", got)
	}

	// The child's turn closes: the same stretch is asked on the next tick.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.SessionActivity = executor.SessionActivityEnded
	}); err != nil {
		t.Fatal(err)
	}
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 1 {
		t.Fatalf("hints = %d after the child turn closed, want the delayed one", len(posts.all()))
	}

	// A delegation whose child was never observed is not a running child.
	other, err := st.CreateIntent(model.Intent{Title: "子会话没观察到"})
	if err != nil {
		t.Fatal(err)
	}
	_, otherRun, err := st.StartIntentRun(other.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(otherRun.ID, func(r *model.Run) {
		r.StartedAt = now.Add(-40 * time.Minute)
		r.ObservedResults = 1
		r.FirstObservationAt = nudgeTime(now.Add(-20 * time.Minute))
		r.SessionActivity = executor.SessionActivityUnknown
	}); err != nil {
		t.Fatal(err)
	}
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 2 {
		t.Fatalf("hints = %d, want one for the run whose child state is unknown", len(posts.all()))
	}
}
