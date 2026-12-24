package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestRecoverSettlesRunningRunsAndLeavesSessionMarkers(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))

	in, err := st.CreateIntent(model.Intent{Title: "重启前在跑的意图"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}

	caseDir := filepath.Join(dir, "cases", in.ID, ".saker")
	if err := os.MkdirAll(caseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(caseDir, "aop-session.json")
	if err := os.WriteFile(markerPath, []byte(`{"url":"http://127.0.0.1:18767","agent":"local","session":"s1"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	s.Recover()

	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run disappeared")
	}
	if got.Status != model.RunCanceled || got.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run = %s/%s, want canceled/%s", got.Status, got.CancelCause, model.CancelCauseRestart)
	}
	settled, ok := st.GetIntent(in.ID)
	if !ok {
		t.Fatal("intent disappeared")
	}
	if settled.Status != model.StatusPending {
		t.Fatalf("intent status = %s, want pending", settled.Status)
	}
	if settled.ClaimedBy != "" {
		t.Fatalf("intent claim survived the restart: %q", settled.ClaimedBy)
	}
	if _, err := os.Stat(markerPath); err != nil {
		t.Fatalf("Recover must leave session markers to the host sweep: %v", err)
	}
}
