package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestNoteRunStartedIsTheFirstJournalLine(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, err := st.CreateIntent(model.Intent{Title: "started fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)

	s.noteRunStarted(run.ID, in.ID, "dispatch", `C:\case\in_x`)
	s.closeJournal(run.ID)

	lines := readJournalFileLines(t, s.DataDir, run.ID)
	if len(lines) != 1 {
		t.Fatalf("journal holds %d lines, want 1: %v", len(lines), lines)
	}
	got := lines[0]
	if got["kind"] != "run_started" || got["run_id"] != run.ID || got["intent_id"] != in.ID {
		t.Fatalf("first line = %v, want run_started for %s/%s", got, run.ID, in.ID)
	}
	if got["source"] != "dispatch" || got["pid"] == nil || got["work_dir"] == nil {
		t.Fatalf("first line lacks dispatch/pid/work_dir: %v", got)
	}
}

func TestNoteRunCancelCauseRecordsTheCause(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, err := st.CreateIntent(model.Intent{Title: "cancel fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)
	s.Lifecycle.SetCancelCause(run.ID, model.CancelCauseWatchdog)
	s.noteRunCancelCause(run.ID)
	s.closeJournal(run.ID)

	lines := readJournalFileLines(t, s.DataDir, run.ID)
	if len(lines) != 1 || lines[0]["kind"] != "run_cancel" || lines[0]["cause"] != model.CancelCauseWatchdog {
		t.Fatalf("journal = %v, want one run_cancel with cause %q", lines, model.CancelCauseWatchdog)
	}

	s2, st2 := newFocusTestServer(t)
	in2, err := st2.CreateIntent(model.Intent{Title: "no cause"})
	if err != nil {
		t.Fatal(err)
	}
	_, run2, err := st2.StartIntentRun(in2.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s2, run2.ID)
	s2.noteRunCancelCause(run2.ID)
	s2.closeJournal(run2.ID)
	if lines := readJournalFileLines(t, s2.DataDir, run2.ID); len(lines) != 0 {
		t.Fatalf("journal = %v, want no run_cancel when no cause was recorded", lines)
	}
}

func TestAppendJournalOnDiskRecordsARestartCancel(t *testing.T) {
	s, st := newFocusTestServer(t)
	in, err := st.CreateIntent(model.Intent{Title: "recover fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)
	s.noteRunStarted(run.ID, in.ID, "dispatch", "")
	s.closeJournal(run.ID)

	if err := s.appendJournalOnDisk(run.ID, map[string]any{
		"kind": "run_cancel", "cause": model.CancelCauseRestart, "source": "recover",
	}); err != nil {
		t.Fatal(err)
	}
	lines := readJournalFileLines(t, s.DataDir, run.ID)
	if len(lines) != 2 {
		t.Fatalf("journal holds %d lines, want 2: %v", len(lines), lines)
	}
	last := lines[len(lines)-1]
	if last["kind"] != "run_cancel" || last["cause"] != model.CancelCauseRestart || last["source"] != "recover" {
		t.Fatalf("last line = %v, want run_cancel restart/recover", last)
	}

	orphan := run.ID + "_orphan"
	if err := os.MkdirAll(filepath.Join(s.DataDir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.appendJournalOnDisk(orphan, map[string]any{"kind": "run_cancel", "cause": model.CancelCauseRestart}); err != nil {
		t.Fatal(err)
	}
	if lines := readJournalFileLines(t, s.DataDir, orphan); len(lines) != 1 {
		t.Fatalf("orphan journal holds %d lines, want 1", len(lines))
	}
}
