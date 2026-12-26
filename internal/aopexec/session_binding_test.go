package aopexec

import "testing"

func TestSessionForRunRejectsAStaleMarkerUntilBoundToTheNewRun(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSession(dir, SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadSessionForRun(dir, "run-new"); ok {
		t.Fatal("a marker from an older run was advertised to a new run")
	}
	if err := BindSession(dir, "run-new", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadSessionForRun(dir, "run-new"); ok {
		t.Fatal("the old marker became live before the new session id was bound")
	}
	if _, ok := ReadSessionForRun(dir, "run-old"); ok {
		t.Fatal("the previous run still owns the marker after rebinding")
	}
	if err := BindSession(dir, "run-new", "sess-new"); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadSessionForRun(dir, "run-new"); ok {
		t.Fatal("a binding to a session other than the marker was accepted")
	}
	if err := WriteSession(dir, SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-new"}); err != nil {
		t.Fatal(err)
	}
	info, ok := ReadSessionForRun(dir, "run-new")
	if !ok || info.Session != "sess-new" {
		t.Fatalf("bound session = %+v, ok=%v", info, ok)
	}
}
