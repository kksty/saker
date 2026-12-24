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
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 1 {
		t.Fatalf("the same stretch got a second hint: %d posts", len(posts.all()))
	}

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

	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.SessionActivity = executor.SessionActivityEnded
	}); err != nil {
		t.Fatal(err)
	}
	s.nudgeUnledgeredObservations(now)
	if len(posts.all()) != 1 {
		t.Fatalf("hints = %d after the child turn closed, want the delayed one", len(posts.all()))
	}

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
