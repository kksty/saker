package aopexec

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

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

func TestFreshSessionFallbackNeverAcceptsAnOldMarker(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSession(dir, SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, ".saker", "aop-session.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadSessionFreshSince(dir, time.Now().Add(-time.Minute)); ok {
		t.Fatal("a marker older than the run was accepted through the compatibility fallback")
	}
	if _, ok := ReadSessionFreshSince(dir, old.Add(-time.Minute)); !ok {
		t.Fatal("a marker written after the run start was rejected")
	}
}

func TestFreshSessionFallbackStopsOnceABindingExists(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSession(dir, SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-old"}); err != nil {
		t.Fatal(err)
	}
	if err := BindSession(dir, "run-new", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadSessionFreshSince(dir, time.Now().Add(-time.Hour)); ok {
		t.Fatal("FreshSince bypassed an existing empty binding")
	}
	if _, ok := ReadSessionForRunLegacy(dir, "run-new", "", time.Now().Add(-time.Hour)); ok {
		t.Fatal("legacy helper bypassed an existing empty binding")
	}
}

func TestBindinglessLegacyResolutionKeepsOwnershipOrder(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSession(dir, SessionInfo{URL: "http://host:18766", Agent: "local", Session: "sess-ledger"}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, ".saker", "aop-session.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if info, ok := ReadSessionForRunLegacy(dir, "run-old", "sess-ledger", time.Now()); !ok || info.Session != "sess-ledger" {
		t.Fatalf("ledger session match = %+v, %v", info, ok)
	}
	if _, ok := ReadSessionForRunLegacy(dir, "run-old", "sess-other", time.Now()); ok {
		t.Fatal("a ledger session id that differs from the marker was accepted")
	}
	if _, ok := ReadSessionForRunLegacy(dir, "run-old", "", time.Now()); ok {
		t.Fatal("an old marker without freshness was accepted for a bindingless run")
	}
	if info, ok := ReadSessionForRunLegacy(dir, "run-old", "", old.Add(-time.Minute)); !ok || info.Session != "sess-ledger" {
		t.Fatalf("fresh legacy marker = %+v, %v", info, ok)
	}
}
