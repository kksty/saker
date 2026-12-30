package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseManifestAutoEvidenceLimitOmittedNullZeroPositiveAndNegative(t *testing.T) {
	base := `"id":"p1","name":"fixture","kind":"pentest","created":"2026-01-02T03:04:05Z"`
	for _, tc := range []struct {
		name    string
		raw     string
		want    *int
		wantErr string
	}{
		{"omitted inherits", `{` + base + `}`, nil, ""},
		{"null inherits", `{` + base + `,"auto_evidence_limit":null}`, nil, ""},
		{"zero disables", `{` + base + `,"auto_evidence_limit":0}`, intPtr(0), ""},
		{"positive overrides", `{` + base + `,"auto_evidence_limit":7}`, intPtr(7), ""},
		{"negative rejected", `{` + base + `,"auto_evidence_limit":-1}`, nil, "auto_evidence_limit"},
		{"fraction rejected", `{` + base + `,"auto_evidence_limit":1.5}`, nil, "auto_evidence_limit"},
		{"string rejected", `{` + base + `,"auto_evidence_limit":"3"}`, nil, "auto_evidence_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ParseManifest([]byte(tc.raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ParseManifest error = %v, want it to name %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseManifest: %v", err)
			}
			if !reflect.DeepEqual(m.AutoEvidenceLimit, tc.want) {
				t.Fatalf("auto_evidence_limit = %v, want %v", m.AutoEvidenceLimit, tc.want)
			}
			got, ok := m.AutoEvidenceLimitOverride()
			if tc.want == nil {
				if ok {
					t.Fatalf("inherited limit reported an override: %d", got)
				}
			} else if !ok || got != *tc.want {
				t.Fatalf("override = %d, %v; want %d, true", got, ok, *tc.want)
			}
		})
	}
}

func TestUpdateSettingsAutoEvidenceLimitInheritZeroPositiveAndRollback(t *testing.T) {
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

	three := 3
	timeout := "15m"
	if err := m.UpdateSettings(p.ID, SettingsUpdate{
		SetMaxRuns: true, MaxRuns: &three, RoundTimeout: &timeout,
		SetAutoEvidenceLimit: true, AutoEvidenceLimit: intPtr(4),
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if commits != 1 {
		t.Fatalf("commits = %d, want 1: all three fields belong to one manifest write", commits)
	}
	if v, ok := p.AutoEvidenceLimitOverride(); !ok || v != 4 {
		t.Fatalf("live auto_evidence_limit = %d, %v; want 4, true", v, ok)
	}

	zero := 0
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: &zero}); err != nil {
		t.Fatalf("set zero: %v", err)
	}
	if v, ok := p.AutoEvidenceLimitOverride(); !ok || v != 0 {
		t.Fatalf("live auto_evidence_limit = %d, %v; want 0, true (0 disables)", v, ok)
	}
	if v, ok := p.MaxRunsOverride(); !ok || v != 3 {
		t.Fatalf("an auto-evidence-only save changed max_runs: %d, %v", v, ok)
	}
	if got := p.RoundTimeoutRaw(); got != "15m" {
		t.Fatalf("an auto-evidence-only save changed round_timeout: %q", got)
	}

	path := filepath.Join(p.Dir, ManifestFile)
	beforeRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := p.Manifest
	boom := errors.New("disk full (injected)")
	restoreFail := SetManifestCommitForTests(func(_ *Project, _ func() error) error { return boom })
	five := 5
	err = m.UpdateSettings(p.ID, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: &five})
	restoreFail()
	if !errors.Is(err, boom) {
		t.Fatalf("failed commit error = %v, want the injected failure", err)
	}
	if !reflect.DeepEqual(p.Manifest, before) {
		t.Fatalf("failed commit changed the live manifest: %+v", p.Manifest)
	}
	afterRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeRaw, afterRaw) {
		t.Fatalf("failed commit rewrote project.json:\n before=%s\n after =%s", beforeRaw, afterRaw)
	}
	if v, ok := p.AutoEvidenceLimitOverride(); !ok || v != 0 {
		t.Fatalf("failed commit left auto_evidence_limit = %d, %v; want 0, true", v, ok)
	}

	if err := m.SetAutoEvidenceLimit(p.ID, intPtr(-1)); err == nil || !strings.Contains(err.Error(), "auto_evidence_limit") {
		t.Fatalf("negative set error = %v, want it to name auto_evidence_limit", err)
	}
	if v, ok := p.AutoEvidenceLimitOverride(); !ok || v != 0 {
		t.Fatalf("negative set changed the live override: %d, %v", v, ok)
	}
	negative := -1
	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: &negative}); err == nil {
		t.Fatal("UpdateSettings accepted a negative auto_evidence_limit")
	}

	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: nil}); err != nil {
		t.Fatalf("clear auto_evidence_limit: %v", err)
	}
	if _, ok := p.AutoEvidenceLimitOverride(); ok {
		t.Fatal("null auto_evidence_limit did not clear the override")
	}
	if v, ok := p.MaxRunsOverride(); !ok || v != 3 {
		t.Fatalf("clearing auto_evidence_limit changed max_runs: %d, %v", v, ok)
	}
	if got := p.RoundTimeoutRaw(); got != "15m" {
		t.Fatalf("clearing auto_evidence_limit changed round_timeout: %q", got)
	}

	if err := m.UpdateSettings(p.ID, SettingsUpdate{RoundTimeout: &timeout}); err != nil {
		t.Fatalf("timeout-only save: %v", err)
	}
	if _, ok := p.AutoEvidenceLimitOverride(); ok {
		t.Fatal("an unrelated settings save restored the cleared auto_evidence_limit")
	}

	if err := m.UpdateSettings(p.ID, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: intPtr(6)}); err != nil {
		t.Fatalf("set six: %v", err)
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
	if v, ok := again.AutoEvidenceLimitOverride(); !ok || v != 6 {
		t.Fatalf("reopened auto_evidence_limit = %d, %v; want 6, true", v, ok)
	}
	if v, ok := again.MaxRunsOverride(); !ok || v != 3 {
		t.Fatalf("reopened max_runs = %d, %v; want 3, true", v, ok)
	}
	if got := again.RoundTimeoutRaw(); got != "15m" {
		t.Fatalf("reopened round_timeout = %q; want 15m", got)
	}

	rawManifest, err := os.ReadFile(filepath.Join(p.Dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(rawManifest, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["auto_evidence_limit"] != float64(6) {
		t.Fatalf("project.json auto_evidence_limit = %v, want 6", stored["auto_evidence_limit"])
	}
}

func TestEffectiveAutoEvidenceLimitResolution(t *testing.T) {
	p := &Project{}
	if limit, source := p.EffectiveAutoEvidenceLimit(5); limit != 5 || source != "instance" {
		t.Fatalf("inherited effective limit = %d/%q, want 5/instance", limit, source)
	}
	if limit, source := p.EffectiveAutoEvidenceLimit(-2); limit != 0 || source != "instance" {
		t.Fatalf("negative instance default effective limit = %d/%q, want 0/instance", limit, source)
	}
	zero := 0
	p.AutoEvidenceLimit = &zero
	if limit, source := p.EffectiveAutoEvidenceLimit(5); limit != 0 || source != "project" {
		t.Fatalf("zero override effective limit = %d/%q, want 0/project", limit, source)
	}
	two := 2
	p.AutoEvidenceLimit = &two
	if limit, source := p.EffectiveAutoEvidenceLimit(5); limit != 2 || source != "project" {
		t.Fatalf("positive override effective limit = %d/%q, want 2/project", limit, source)
	}
}

func intPtr(v int) *int { return &v }
