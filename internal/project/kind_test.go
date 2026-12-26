package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestInvalidManifestIsSkippedWithoutGuessingKindOrCreationTime(t *testing.T) {
	for _, tc := range []struct{ field, value, reason string }{
		{"kind", "", "项目类型"}, {"kind", "unknown", "项目类型"}, {"created", "", "创建时间"},
	} {
		t.Run(tc.field+"-"+tc.value, func(t *testing.T) {
			root := t.TempDir()
			m, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			p, err := m.Create("fixture", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Store.Close(); err != nil {
				t.Fatal(err)
			}
			fields := map[string]string{"kind": KindPentest, "created": "2026-11-01T10:00:00Z"}
			if tc.value == "" {
				delete(fields, tc.field)
			} else {
				fields[tc.field] = tc.value
			}
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(p.Dir, ManifestFile)
			if err := os.WriteFile(path, body, 0o644); err != nil {
				t.Fatal(err)
			}
			loaded, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			if skipped, ok := loaded.SkippedProject(p.ID); !ok || loaded.Get(p.ID) != nil || !strings.Contains(skipped.Err, tc.reason) {
				t.Fatalf("invalid manifest not reported: %+v", skipped)
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != string(body) {
				t.Fatalf("opening changed the invalid manifest: %s, %v", raw, err)
			}
		})
	}
}
