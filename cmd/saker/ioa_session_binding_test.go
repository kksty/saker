package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestProjectionAttributesOldMarkerOnlyToItsRecordedRun(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	in, err := p.Store.CreateIntent(model.Intent{Title: "扫 A"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-old", Status: model.RunDone, StartedAt: now.Add(-time.Hour), EndedAt: &now})
	if err != nil {
		t.Fatal(err)
	}
	_, cur, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-old")

	bySession := projectParticipants(&kit{proj: p, srv: srv})
	got, ok := bySession["sess-old"]
	if !ok {
		t.Fatalf("old recorded session missing from projection: %+v", bySession)
	}
	if got.RunID != old.ID || got.Generation != 0 {
		t.Fatalf("old session attributed to run=%q generation=%d, want recorded run %q (current run is %q)", got.RunID, got.Generation, old.ID, cur.ID)
	}
}

func TestProjectionAndLabelsUseBoundSessionForTheCurrentRun(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	in, err := p.Store.CreateIntent(model.Intent{Title: "扫 A"})
	if err != nil {
		t.Fatal(err)
	}
	_, cur, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p.CaseDir, in.ID)
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-bound")
	if err := aopexec.BindSession(dir, cur.ID, "sess-bound"); err != nil {
		t.Fatal(err)
	}
	bySession := projectParticipants(&kit{proj: p, srv: srv})
	got, ok := bySession["sess-bound"]
	if !ok || got.RunID != cur.ID {
		t.Fatalf("bound current session = %+v ok=%v, want run %q", got, ok, cur.ID)
	}
	if labels := sessionLabels(&kit{proj: p, srv: srv}); labels["sess-bound"] != in.Title {
		t.Fatalf("session labels = %+v, want %q for the bound live session", labels, in.Title)
	}
}

func TestOldCommanderMarkerNeitherWakesNorLabelsWithoutItsRun(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	k := &kit{proj: p, srv: srv}
	dir := filepath.Join(srv.CommanderDir(), ".saker")
	if err := writeTestMarker(dir, "sess-cmd-old"); err != nil {
		t.Fatal(err)
	}
	if commanderMailTarget(k, ioa.Address{SessionID: "sess-cmd-old"}) {
		t.Fatal("an unrecorded old commander marker scheduled a commander round")
	}
	if labels := sessionLabels(k); labels["sess-cmd-old"] != "" {
		t.Fatalf("old commander marker was labelled without a run: %+v", labels)
	}
	if !commanderMailTarget(k, ioa.Address{SessionID: commanderSentinel(p.ID)}) {
		t.Fatal("the project's commander sentinel was rejected")
	}
}

func TestUnrecordedOldMarkerDoesNotEnterProjection(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	in, err := p.Store.CreateIntent(model.Intent{Title: "扫 A"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-unrecorded")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(p.CaseDir, in.ID, ".saker", "aop-session.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Store.StartIntentRun(in.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := projectParticipants(&kit{proj: p, srv: srv})["sess-unrecorded"]; ok {
		t.Fatal("a marker with no owning run/binding entered the participant projection")
	}
}

func writeTestMarker(dir, session string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body := []byte(`{"session":"` + session + `"}`)
	return os.WriteFile(filepath.Join(dir, "aop-session.json"), body, 0o600)
}
