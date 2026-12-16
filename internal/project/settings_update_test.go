package project

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The settings save owns two manifest fields, max_runs and round_timeout. The
// old hub handler called SetMaxRuns and SetRoundTimeout in sequence: the first
// write could succeed and the second fail, leaving a half-applied save on disk
// behind an error response. UpdateSettings is the one commit for both fields;
// this test pins that it commits once and that a reopen sees both values.
func TestUpdateSettingsCommitsBothFieldsOnce(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("fixture", "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })

	commits := 0
	restore := SetManifestCommitForTests(func(_ *Project, commit func() error) error {
		commits++
		return commit()
	})
	defer restore()

	limit := 4
	timeout := "15m"
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &limit, RoundTimeout: &timeout}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if commits != 1 {
		t.Fatalf("commits = %d, want 1: both fields belong to one manifest write (a two-write update leaves the first field on disk when the second fails)", commits)
	}
	if v, ok := p.MaxRunsOverride(); !ok || v != 4 {
		t.Fatalf("live max_runs = %d, %v; want 4, true", v, ok)
	}
	if got := p.RoundTimeoutRaw(); got != "15m" {
		t.Fatalf("live round_timeout = %q; want 15m", got)
	}

	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if v, ok := again.MaxRunsOverride(); !ok || v != 4 {
		t.Fatalf("reopened max_runs = %d, %v; want 4, true", v, ok)
	}
	if got := again.RoundTimeoutRaw(); got != "15m" {
		t.Fatalf("reopened round_timeout = %q; want 15m", got)
	}
}

// A failed commit must restore both fields in memory and leave the stored
// manifest byte-for-byte untouched. The error is a storage failure, not
// ErrProjectNotFound, so the hub can answer 500 instead of 404.
func TestUpdateSettingsFailedCommitRestoresBothFields(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("fixture", "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })

	two := 2
	five := "5m"
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &two, RoundTimeout: &five}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	path := filepath.Join(p.Dir, ManifestFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := p.Manifest

	boom := errors.New("disk full (injected)")
	restore := SetManifestCommitForTests(func(_ *Project, _ func() error) error { return boom })
	defer restore()
	eight := 8
	ten := "10m"
	err = m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &eight, RoundTimeout: &ten})
	if !errors.Is(err, boom) {
		t.Fatalf("error %v does not wrap the injected failure", err)
	}
	if errors.Is(err, ErrProjectNotFound) {
		t.Fatal("a storage failure was reported as a missing project; the hub would answer 404")
	}
	if !reflect.DeepEqual(p.Manifest, before) {
		t.Fatalf("failed commit changed the live manifest: got %+v, want %+v", p.Manifest, before)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, after) {
		t.Fatalf("failed commit changed project.json: got %s, want %s", after, raw)
	}

	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if v, ok := again.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("reopened max_runs = %d, %v; want 2, true", v, ok)
	}
	if got := again.RoundTimeoutRaw(); got != "5m" {
		t.Fatalf("reopened round_timeout = %q; want 5m", got)
	}

	// A later successful save must not persist the rejected values.
	restore()
	if err := p.SetPaused(p.IsPaused()); err != nil {
		t.Fatal(err)
	}
	later, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, later) {
		t.Fatal("a later save persisted the rejected settings")
	}
}

// Omitted fields keep their stored value; null clears max_runs; "" clears
// round_timeout; 0 and "0" are deliberate values that must survive as written.
// An empty update must not touch the manifest at all.
func TestUpdateSettingsPreservesOmittedClearZeroAndNullSemantics(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("fixture", "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })

	commits := 0
	restore := SetManifestCommitForTests(func(_ *Project, commit func() error) error {
		commits++
		return commit()
	})
	defer restore()

	four := 4
	ten := "10m"
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &four, RoundTimeout: &ten}); err != nil {
		t.Fatalf("seed both: %v", err)
	}
	// max_runs omitted: round_timeout changes alone, max_runs stays 4.
	zeroStr := "0"
	if err := m.UpdateSettings(p.ID, SettingsUpdate{RoundTimeout: &zeroStr}); err != nil {
		t.Fatalf("timeout-only update: %v", err)
	}
	if v, ok := p.MaxRunsOverride(); !ok || v != 4 {
		t.Fatalf("omitted max_runs = %d, %v; want unchanged 4", v, ok)
	}
	if got := p.RoundTimeoutRaw(); got != "0" {
		t.Fatalf("round_timeout = %q; want \"0\" (unlimited)", got)
	}
	// round_timeout omitted: max_runs 0 is uncapped, timeout stays "0".
	zero := 0
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &zero}); err != nil {
		t.Fatalf("max_runs-only update: %v", err)
	}
	if v, ok := p.MaxRunsOverride(); !ok || v != 0 {
		t.Fatalf("max_runs 0 = %d, %v; want 0, true (uncapped)", v, ok)
	}
	if got := p.RoundTimeoutRaw(); got != "0" {
		t.Fatalf("omitted round_timeout = %q; want unchanged \"0\"", got)
	}
	// null clears max_runs only; round_timeout stays.
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: nil}); err != nil {
		t.Fatalf("clear max_runs: %v", err)
	}
	if _, ok := p.MaxRunsOverride(); ok {
		t.Fatal("null max_runs did not clear the override")
	}
	if got := p.RoundTimeoutRaw(); got != "0" {
		t.Fatalf("round_timeout after clearing max_runs = %q; want unchanged \"0\"", got)
	}
	// "" clears round_timeout only; max_runs stays cleared.
	empty := ""
	if err := m.UpdateSettings(p.ID, SettingsUpdate{RoundTimeout: &empty}); err != nil {
		t.Fatalf("clear round_timeout: %v", err)
	}
	if got := p.RoundTimeoutRaw(); got != "" {
		t.Fatalf("round_timeout = %q; want inherit (empty)", got)
	}
	if _, ok := p.MaxRunsOverride(); ok {
		t.Fatal("clearing round_timeout restored a max_runs override")
	}

	// An update that names no field is not a write.
	before := commits
	if err := m.UpdateSettings(p.ID, SettingsUpdate{}); err != nil {
		t.Fatalf("empty update: %v", err)
	}
	if commits != before {
		t.Fatalf("empty update committed %d time(s), want 0", commits-before)
	}
}

// Missing projects and malformed values are distinct errors: only the former
// wraps ErrProjectNotFound, and validation fails before any write.
func TestUpdateSettingsErrorsDistinguishNotFoundValidationAndStorage(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eight := 8
	err = m.UpdateSettings("p-missing", SettingsUpdate{SetMaxRuns: true, MaxRuns: &eight})
	if !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("missing project error = %v; want ErrProjectNotFound", err)
	}
	if err == nil || !strings.Contains(err.Error(), "没有这个项目：p-missing") {
		t.Fatalf("missing project message = %v", err)
	}

	p, err := m.Create("fixture", "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	bad := "nope"
	err = m.UpdateSettings(p.ID, SettingsUpdate{RoundTimeout: &bad})
	if err == nil {
		t.Fatal("malformed round_timeout was accepted")
	}
	if errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("validation error %v claims the project is missing", err)
	}
	if got := p.RoundTimeoutRaw(); got != "" {
		t.Fatalf("rejected value reached the manifest: %q", got)
	}

	boom := errors.New("disk full (injected)")
	restore := SetManifestCommitForTests(func(_ *Project, _ func() error) error { return boom })
	defer restore()
	err = m.UpdateSettings(p.ID, SettingsUpdate{SetMaxRuns: true, MaxRuns: &eight})
	if !errors.Is(err, boom) || errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("storage failure error = %v; want the injected failure and not ErrProjectNotFound", err)
	}
	if _, ok := p.MaxRunsOverride(); ok {
		t.Fatal("failed commit left max_runs applied in memory")
	}
}

// The seam is for tests in other packages (cmd/saker) that need to fail a
// chosen manifest commit; production code must never call it.
func TestSetManifestCommitForTestsIsNeverCalledFromProductCode(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, dir := range []string{filepath.Join(root, "internal", "project"), filepath.Join(root, "cmd", "saker")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(string(source), "\n") {
				trimmed := strings.TrimSpace(line)
				if !strings.Contains(trimmed, "SetManifestCommitForTests") {
					continue
				}
				if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "func SetManifestCommitForTests") {
					continue // a comment or the declaration itself; only a call is a misuse
				}
				t.Errorf("%s calls the manifest commit test seam from product code: %s", path, trimmed)
			}
		}
	}
}
