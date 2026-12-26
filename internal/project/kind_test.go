package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCreateStoresProjectKindAndRejectsUnknownKinds(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindPentest {
		t.Fatalf("new project kind = %q, want %q", p.Kind, KindPentest)
	}
	raw, err := os.ReadFile(filepath.Join(p.Dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["kind"] != KindPentest {
		t.Fatalf("manifest kind = %v, want %q", stored["kind"], KindPentest)
	}

	before := len(m.All())
	if _, err := m.CreateWithKind("Audit", "acme.example", "audit"); err == nil {
		t.Fatal("unknown project kind was accepted")
	} else if !strings.Contains(err.Error(), "项目类型") {
		t.Fatalf("unknown kind error = %q, want it to name project type", err)
	}
	if got := len(m.All()); got != before {
		t.Fatalf("a rejected kind left a project behind: %d → %d", before, got)
	}
	if _, err := os.Stat(filepath.Join(root, "audit")); !os.IsNotExist(err) {
		t.Fatalf("a rejected kind created a directory: %v", err)
	}
}

func TestLegacyManifestWithoutKindReadsAsPentestAndUnknownKindIsSkipped(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("legacy", "legacy.example")
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(p.Dir, ManifestFile)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	delete(stored, "kind")
	legacy, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := load(root, p.ID, false)
	if err != nil {
		t.Fatalf("an old manifest without kind was rejected: %v", err)
	}
	defer loaded.Store.Close()
	if loaded.Kind != KindPentest {
		t.Fatalf("legacy project kind = %q, want default %q", loaded.Kind, KindPentest)
	}

	stored["kind"] = "audit"
	invalid, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, invalid, 0o644); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Get(p.ID) != nil {
		t.Fatalf("a project with unknown kind %q was loaded", "audit")
	}
	skipped, ok := opened.SkippedProject(p.ID)
	if !ok || skipped.ID != p.ID || !strings.Contains(skipped.Err, "项目类型") {
		t.Fatalf("skipped project = %+v, want an invalid project kind error", skipped)
	}
	// Keep the created timestamp meaningful for the legacy fixture.
	if loaded.Created.IsZero() || loaded.Created.After(time.Now().Add(time.Minute)) {
		t.Fatalf("legacy project created time = %v", loaded.Created)
	}
}
