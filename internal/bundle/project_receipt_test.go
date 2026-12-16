package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A stale export receipt used to survive import even though the restored
// ledger disagreed. A failed check must leave no project behind.
func TestProjectImportReceiptMatchesArchive(t *testing.T) {
	dir, st, _ := seedProject(t)
	archive := filepath.Join(t.TempDir(), "source.sakerproj")
	m, err := ExportProject(dir, st, archive, "test")
	if err != nil {
		t.Fatal(err)
	}
	items := readZipEntries(t, archive)
	for _, tc := range []struct {
		name   string
		change func(*ProjectManifest)
		want   string
	}{
		{"extraGap", func(m *ProjectManifest) { m.Missing = append(m.Missing, "in_1/tmp/admin.txt") }, "缺失清单"},
		{"repeatedGap", func(m *ProjectManifest) { m.Missing = append(m.Missing, m.Missing[0]) }, "缺失清单"},
		{"files", func(m *ProjectManifest) { m.Counts.Files++ }, "统计"},
		{"bytes", func(m *ProjectManifest) { m.Counts.Bytes++ }, "统计"},
		{"facts", func(m *ProjectManifest) { m.Counts.Facts++ }, "统计"},
		{"evidence", func(m *ProjectManifest) { m.Counts.Evidence++ }, "统计"},
		{"runs", func(m *ProjectManifest) { m.Counts.Runs++ }, "统计"},
		{"intents", func(m *ProjectManifest) { m.Counts.Intents++ }, "统计"},
		// Reading more than one manifest used to silently accept the last.
		{"twoManifests", nil, "重复"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			path := filepath.Join(data, "copy.sakerproj")
			entries := append([]zipEntry(nil), items...)
			if tc.change == nil {
				entries = append(entries, entries[len(entries)-1])
			} else {
				altered := m
				tc.change(&altered)
				raw, err := json.Marshal(altered)
				if err != nil {
					t.Fatal(err)
				}
				entries[len(entries)-1].body = raw
			}
			writeZipEntries(t, path, entries)
			if _, err := ImportProject(path, data); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
			if _, err := os.Stat(filepath.Join(data, "projects", m.Project.ID)); !os.IsNotExist(err) {
				t.Fatal("inconsistent receipt published a project")
			}
		})
	}
}

// A legacy ledger can refer to a file inside runtime-only storage. It
// exists on the sender but is absent on the receiver. Export used to omit
// the gap and produce an archive that failed its own import check.
func TestProjectReceiptCountsExcludedOriginalAsMissing(t *testing.T) {
	dir, st, _ := seedProject(t)
	const uri = "in_1/.verify/leftover.md"
	_, err := st.AddEvidence(model.Evidence{URI: uri, Digest: fmt.Sprintf("%x", sha256Sum([]byte("review scratch")))})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "project.sakerproj")
	m, err := ExportProject(dir, st, out, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Missing) != 2 || !slices.Contains(m.Missing, uri) {
		t.Fatalf("gaps: %v", m.Missing)
	}
	if _, err := ImportProject(out, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// Invalid metadata used to overwrite an existing backup with a package that
// could not be imported, or silently omit a durable file.
func TestProjectExportKeepsLastBackupOnBadMetadata(t *testing.T) {
	for _, file := range []string{"project.json", "operator-actions.jsonl", "state.md", "decisions.jsonl"} {
		t.Run(file, func(t *testing.T) {
			dir, st, _ := seedProject(t)
			path := filepath.Join(dir, file)
			if file == "project.json" {
				if err := os.WriteFile(path, []byte("null"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(t.TempDir(), "backup.sakerproj")
			previous := []byte("previous backup")
			if err := os.WriteFile(out, previous, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ExportProject(dir, st, out, "test"); err == nil || !strings.Contains(err.Error(), file) {
				t.Errorf("expected error naming %s, got %v", file, err)
			}
			if b, err := os.ReadFile(out); err != nil || !bytes.Equal(b, previous) {
				t.Fatal("previous backup replaced")
			}
		})
	}
}

// The sender must still reject an altered original when using ZIP digests.
func TestProjectExportRejectsAlteredOriginal(t *testing.T) {
	dir, st, _ := seedProject(t)
	if err := os.WriteFile(filepath.Join(dir, "cases", "in_1", "tmp", "admin.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportProject(dir, st, filepath.Join(t.TempDir(), "bad.sakerproj"), "test"); err == nil || !strings.Contains(err.Error(), "登记摘要") {
		t.Fatalf("altered original: %v", err)
	}
}

// Repeated payload entries must be rejected during verification, before extraction.
func TestProjectImportRejectsDuplicatePayload(t *testing.T) {
	dir, st, _ := seedProject(t)
	path := filepath.Join(t.TempDir(), "p.sakerproj")
	if _, err := ExportProject(dir, st, path, "test"); err != nil {
		t.Fatal(err)
	}
	entries := readZipEntries(t, path)
	writeZipEntries(t, path, append([]zipEntry{entries[0]}, entries...))
	if _, err := ImportProject(path, t.TempDir()); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("duplicate: %v", err)
	}
}
