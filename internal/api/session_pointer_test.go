package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func sessionPointerFixture(t *testing.T) (*Server, *store.Store, string, model.Intent, model.Run, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "会话定位"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return s, st, dir, in, run, work
}

func TestFreshSessionMarkerCannotClaimARunOrReplaceItsBinding(t *testing.T) {
	s, st, _, _, run, work := sessionPointerFixture(t)
	writeStaleMarker(t, work, run.StartedAt.Add(time.Hour))
	for _, tc := range []struct{ owner, session string }{
		{"", ""}, {run.ID, ""}, {run.ID, "another-session"}, {"another-run", "sess-old"},
	} {
		if tc.owner != "" {
			if err := aopexec.BindSession(work, tc.owner, tc.session); err != nil {
				t.Fatal(err)
			}
		}
		revision := st.Revision()
		s.persistSessionPointer(run.ID, work)
		got, _ := st.GetRun(run.ID)
		owner, session, _ := aopexec.ReadSessionBinding(work)
		if got.SessionID != "" || owner != tc.owner || session != tc.session || revision != st.Revision() {
			t.Fatalf("unverified marker modified ownership: run=%q binding=(%q,%q)", got.SessionID, owner, session)
		}
	}
}

func TestSessionPointerPersistsAndRehydratesMarker(t *testing.T) {
	s, st, _, _, run, work := sessionPointerFixture(t)
	info := aopexec.SessionInfo{
		Node: "local", URL: "http://hub:18766", Agent: "agent-1",
		Session: "sess-1", Turn: "turn-1", Cursor: "c-9",
	}
	if err := aopexec.WriteSession(work, info); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, run.ID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(run.ID, work)

	stored, ok := st.GetRun(run.ID)
	if !ok || stored.SessionID != "sess-1" || stored.SessionURL != "http://hub:18766" ||
		stored.SessionAgent != "agent-1" || stored.SessionTurn != "turn-1" || stored.SessionCursor != "c-9" {
		t.Fatalf("stored run pointer = %+v", stored)
	}

	if err := os.RemoveAll(filepath.Join(work, ".saker")); err != nil {
		t.Fatal(err)
	}
	if _, ok := aopexec.ReadSession(work); ok {
		t.Fatal("marker survived removal")
	}
	fromLedger, ok := s.readSession(work)
	if !ok || fromLedger.Session != "sess-1" || fromLedger.Cursor != "c-9" {
		t.Fatalf("ledger session = %+v, %v", fromLedger, ok)
	}

	s.ensureSessionFile(stored, work)
	rebuilt, ok := aopexec.ReadSession(work)
	if !ok || rebuilt.Session != "sess-1" || rebuilt.Cursor != "c-9" || rebuilt.URL != "http://hub:18766" {
		t.Fatalf("rehydrated marker = %+v, %v", rebuilt, ok)
	}
	if !aopexec.CanResume(work) {
		t.Fatal("rehydrated marker is not resumable")
	}

	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunCanceled
		r.CancelCause = model.CancelCauseOperator
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(work, aopexec.SessionInfo{
		URL: "http://hub:18766", Agent: "agent-1", Session: "sess-1", Cursor: "c-10",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, run.ID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(run.ID, work)
	canceled, _ := st.GetRun(run.ID)
	if canceled.Status != model.RunCanceled || canceled.SessionCursor != "c-10" {
		t.Fatalf("canceled run pointer = %+v", canceled)
	}
}

func TestSessionPointerRotationReplacesTheDirectionAndIsolatesCursors(t *testing.T) {
	s, st, _, in, first, work := sessionPointerFixture(t)
	if err := aopexec.WriteSession(work, aopexec.SessionInfo{
		URL: "http://hub:18766", Agent: "a", Session: "sess-1", Cursor: "c-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, first.ID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(first.ID, work)

	second, err := st.AddRun(model.Run{
		IntentID: in.ID, Node: "local", Status: model.RunRunning,
		StartedAt: first.StartedAt.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, second.ID, "sess-2"); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(work, aopexec.SessionInfo{
		URL: "http://hub:18766", Agent: "a", Session: "sess-2", Cursor: "c-2",
	}); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(second.ID, work)

	latest, ok := s.latestSessionRun(work)
	if !ok || latest.ID != second.ID || latest.SessionID != "sess-2" || latest.SessionCursor != "c-2" {
		t.Fatalf("latest = %+v", latest)
	}
	other, err := st.CreateIntent(model.Intent{Title: "另一个意图"})
	if err != nil {
		t.Fatal(err)
	}
	otherWork := filepath.Join(s.CaseRoot, other.ID)
	if err := os.MkdirAll(otherWork, 0o755); err != nil {
		t.Fatal(err)
	}
	otherRun, err := st.AddRun(model.Run{IntentID: other.ID, Node: "local", Status: model.RunRunning, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(otherWork, aopexec.SessionInfo{
		URL: "http://hub:18766", Agent: "a", Session: "sess-other", Cursor: "c-other",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(otherWork, otherRun.ID, "sess-other"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(otherRun.ID, otherWork)
	if got, _ := s.latestSessionRun(otherWork); got.SessionID != "sess-other" || got.SessionCursor != "c-other" {
		t.Fatalf("other direction pointer = %+v", got)
	}
	if got, _ := s.latestSessionRun(work); got.SessionID != "sess-2" {
		t.Fatalf("rotation leaked across directions: %+v", got)
	}
}

func TestSessionPointerSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.sqlite")
	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	cases := filepath.Join(dir, "cases")
	s := New(st, nil, dir, cases)
	in, err := st.CreateIntent(model.Intent{Title: "重启"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(cases, in.ID)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(work, aopexec.SessionInfo{
		URL: "http://hub:1", Agent: "a", Session: "sess-r", Cursor: "c-r",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, run.ID, "sess-r"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(run.ID, work)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	s2 := New(reopened, nil, dir, cases)
	if err := os.RemoveAll(filepath.Join(work, ".saker")); err != nil {
		t.Fatal(err)
	}
	info, ok := s2.readSession(work)
	if !ok || info.Session != "sess-r" || info.Cursor != "c-r" {
		t.Fatalf("pointer after reopen = %+v, %v", info, ok)
	}
}

func TestCommanderSessionPointerUsesCommanderRuns(t *testing.T) {
	s, st, _, _, _, _ := sessionPointerFixture(t)
	work := s.CommanderDir()
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{Purpose: "commander", Node: "local", Status: model.RunRunning, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := aopexec.WriteSession(work, aopexec.SessionInfo{
		URL: "http://hub:2", Agent: "c", Session: "sess-c", Cursor: "c-c",
	}); err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(work, run.ID, "sess-c"); err != nil {
		t.Fatal(err)
	}
	s.persistSessionPointer(run.ID, work)
	if got, ok := s.readSession(work); !ok || got.Session != "sess-c" || got.Cursor != "c-c" {
		t.Fatalf("commander pointer = %+v, %v", got, ok)
	}
}
