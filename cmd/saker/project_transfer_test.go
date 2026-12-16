package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/bundle"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
)

type importDeadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline, writeDeadline time.Time
}

func (r *importDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.readDeadline = deadline
	return nil
}

func (r *importDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.writeDeadline = deadline
	return nil
}

func transferNode(t *testing.T) *node.Registry {
	t.Helper()
	n, err := node.New([]node.Spec{{ID: "local", AOP: "http://127.0.0.1:1", Token: "test"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestProjectExportAndImportHandlers(t *testing.T) {
	sourceData := t.TempDir()
	mgr, err := project.Open(filepath.Join(sourceData, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("迁移测试", "example.test")
	if err != nil {
		t.Fatal(err)
	}
	// Each project owns an sqlite pool, and t.TempDir's removal is registered when
	// the directory is created — so it runs *after* this cleanup (cleanups are LIFO).
	// Without the close, Windows sees an open handle on ledger.sqlite/-wal/-shm while
	// RemoveAll walks the tree and fails with "The directory is not empty". Closing
	// here is the deterministic fix; a sleep would only make the window less likely.
	t.Cleanup(func() { _ = p.Store.Close() })
	if err := os.MkdirAll(filepath.Join(p.CaseDir, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.CaseDir, "in_1", "proof.txt"), []byte("proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Digest: "c1cda26362828b69266512052b97cb3729e3b052e4ade47c0a1e3383defe73c7", IntentID: "in_1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	srv := api.New(p.Store, nil, p.Dir, p.CaseDir)
	sourceHub := &hub{
		ctx:  context.Background(),
		cfg:  hubConfig{DataDir: sourceData, NoDecider: true},
		mgr:  mgr,
		kits: map[string]*kit{p.ID: {proj: p, srv: srv}},
	}
	rec := httptest.NewRecorder()
	sourceHub.exportProject(rec, httptest.NewRequest(http.MethodPost, "/api/projects/"+p.ID+"/export", nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	var exported struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if exported.Name == "" || !strings.HasSuffix(exported.Name, ".sakerproj") {
		t.Fatalf("export name = %q", exported.Name)
	}
	archive := filepath.Join(sourceData, "exports", exported.Name)
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("archive missing: %v", err)
	}
	download := httptest.NewRecorder()
	sourceHub.serveExport(download, httptest.NewRequest(http.MethodGet, "/api/exports/"+exported.Name, nil))
	if download.Code != http.StatusOK || !strings.HasPrefix(download.Body.String(), "PK") {
		t.Fatalf("download = %d len=%d", download.Code, download.Body.Len())
	}

	// Import into an independent instance. The archive is uploaded as the body,
	// which is the console path; the JSON path is covered by the same function.
	targetData := t.TempDir()
	targetMgr, err := project.Open(filepath.Join(targetData, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	targetHub := &hub{
		ctx:  context.Background(),
		cfg:  hubConfig{DataDir: targetData, NoDecider: true, Nodes: transferNode(t)},
		mgr:  targetMgr,
		kits: map[string]*kit{},
	}
	body, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/projects/import", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/zip")
	transfer := &importDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	targetHub.importProject(transfer, req)
	if transfer.Code != http.StatusCreated {
		t.Fatalf("import = %d %s", transfer.Code, transfer.Body.String())
	}
	// The default write deadline can expire during a permitted long upload.
	if transfer.readDeadline.IsZero() || !transfer.writeDeadline.After(transfer.readDeadline) {
		t.Fatalf("upload read deadline %s leaves no response budget %s", transfer.readDeadline, transfer.writeDeadline)
	}
	got := targetMgr.Get(p.ID)
	if got == nil {
		t.Fatalf("imported project %s is not registered", p.ID)
	}
	// The import opens its own ledger: same reason as above, close it before
	// t.TempDir removes the tree.
	t.Cleanup(func() { _ = got.Store.Close() })
	if !got.IsPaused() {
		t.Fatal("imported project must stay paused")
	}
	if _, err := os.Stat(filepath.Join(got.CaseDir, "in_1", "proof.txt")); err != nil {
		t.Fatalf("imported evidence missing: %v", err)
	}

	// A running project cannot be exported: the archive must describe one state.
	if err := p.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	sourceHub.exportProject(rec, httptest.NewRequest(http.MethodPost, "/api/projects/"+p.ID+"/export", nil), p.ID)
	if rec.Code != http.StatusConflict {
		t.Fatalf("export while running = %d %s", rec.Code, rec.Body.String())
	}
}

// transferManifest is the export/import response's manifest as the console
// reads it. It mirrors bundle.ProjectManifest's JSON, kept as a test-local
// shape so a field rename in the bundle package does not silently satisfy the
// console contract.
type transferManifest struct {
	Format        string `json:"format"`
	Version       int    `json:"version"`
	ExportedAt    string `json:"exported_at"`
	SourceVersion string `json:"source_version"`
	Project       struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Counts struct {
		Intents  int   `json:"intents"`
		Facts    int   `json:"facts"`
		Evidence int   `json:"evidence"`
		Runs     int   `json:"runs"`
		Files    int   `json:"files"`
		Bytes    int64 `json:"bytes"`
	} `json:"counts"`
	Missing []string `json:"missing"`
}

type transferExportAnswer struct {
	Name     string           `json:"name"`
	URL      string           `json:"url"`
	Manifest transferManifest `json:"manifest"`
}

type transferImportAnswer struct {
	Project struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Manifest transferManifest `json:"manifest"`
}

// newTransferSource creates a paused project with one readable original and one
// evidence row whose original is already gone, then exports it through the
// handler. The gap is what docs/07 §3 asks the operator to see: the export
// succeeds, and the package manifest records which original it could not carry.
func newTransferSource(t *testing.T) (*hub, *project.Manager, *project.Project, string, transferExportAnswer) {
	t.Helper()
	dataDir := t.TempDir()
	mgr, err := project.Open(filepath.Join(dataDir, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("迁移完整性", "example.test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	if err := os.MkdirAll(filepath.Join(p.CaseDir, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	proof := []byte("proof")
	if err := os.WriteFile(filepath.Join(p.CaseDir, "in_1", "proof.txt"), proof, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(proof)
	if _, err := p.Store.AddEvidence(model.Evidence{
		URI: "in_1/proof.txt", Digest: hex.EncodeToString(sum[:]), IntentID: "in_1",
	}); err != nil {
		t.Fatal(err)
	}
	// The ledger row stays; the original was removed before the export.
	if _, err := p.Store.AddEvidence(model.Evidence{URI: "in_1/gone.txt", IntentID: "in_1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	srv := api.New(p.Store, nil, p.Dir, p.CaseDir)
	h := &hub{
		ctx:  context.Background(),
		cfg:  hubConfig{DataDir: dataDir, NoDecider: true},
		mgr:  mgr,
		kits: map[string]*kit{p.ID: {proj: p, srv: srv}},
	}
	rec := httptest.NewRecorder()
	h.exportProject(rec, httptest.NewRequest(http.MethodPost, "/api/projects/"+p.ID+"/export", nil), p.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	var ans transferExportAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		t.Fatal(err)
	}
	return h, mgr, p, filepath.Join(dataDir, "exports", ans.Name), ans
}

// newTransferTarget is an independent, empty instance the archive is imported
// into.
func newTransferTarget(t *testing.T) (string, *project.Manager, *hub) {
	t.Helper()
	dataDir := t.TempDir()
	mgr, err := project.Open(filepath.Join(dataDir, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &hub{
		ctx:  ctx,
		cfg:  hubConfig{DataDir: dataDir, NoDecider: true, Nodes: transferNode(t)},
		mgr:  mgr,
		kits: map[string]*kit{},
	}
	return dataDir, mgr, h
}

// uploadProjectArchive posts the archive as the console does (the request body
// is the .sakerproj file) and returns the status and raw JSON body.
func uploadProjectArchive(t *testing.T, h *hub, archive string) (int, []byte) {
	t.Helper()
	body, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/projects/import", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/zip")
	rec := &importDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h.importProject(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// requireNoImportedProject proves a rejected import leaves nothing behind that
// looks like a project: no manager entry, no project directory, no staging
// directory.
func requireNoImportedProject(t *testing.T, dataDir, id string, mgr *project.Manager) {
	t.Helper()
	if mgr.Get(id) != nil {
		t.Fatalf("a rejected import registered project %s", id)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "projects", id)); !os.IsNotExist(err) {
		t.Fatalf("a rejected import left project directory %s: %v", id, err)
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, ".transfer"))
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "project-") || strings.HasPrefix(entry.Name(), "upload-") {
			t.Fatalf("a rejected import left transfer scratch behind: %s", entry.Name())
		}
	}
}

type transferZipEntry struct {
	name string
	body []byte
}

func readTransferZip(t *testing.T, path string) []transferZipEntry {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out []transferZipEntry
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, transferZipEntry{name: zf.Name, body: body})
	}
	return out
}

func writeTransferZip(t *testing.T, path string, entries []transferZipEntry) {
	t.Helper()
	f, err := os.Create(path + ".tmp")
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

func rewriteTransferManifest(t *testing.T, archive string, edit func(*bundle.ProjectManifest)) {
	t.Helper()
	entries := readTransferZip(t, archive)
	changed := false
	for i := range entries {
		if entries[i].name != bundle.ProjectManifestFile {
			continue
		}
		var m bundle.ProjectManifest
		if err := json.Unmarshal(entries[i].body, &m); err != nil {
			t.Fatal(err)
		}
		edit(&m)
		body, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		entries[i].body = body
		changed = true
	}
	if !changed {
		t.Fatalf("archive %s has no %s entry", archive, bundle.ProjectManifestFile)
	}
	writeTransferZip(t, archive, entries)
}

// docs/07 §3's "导出前删去一份合成原件" sample: export succeeds and records the
// missing original; the import response carries the same list, the receiver's
// ledger keeps the row without inventing bytes, and a second export from the
// imported project still records the gap.
func TestProjectTransferMissingOriginalSurvivesExportAndImport(t *testing.T) {
	_, _, sourceProject, archive, exported := newTransferSource(t)
	if exported.Name == "" || !strings.HasSuffix(exported.Name, ".sakerproj") {
		t.Fatalf("export name = %q", exported.Name)
	}
	if !strings.HasSuffix(exported.URL, exported.Name) {
		t.Fatalf("export url = %q, name = %q", exported.URL, exported.Name)
	}
	wantMissing := []string{"in_1/gone.txt"}
	if !reflect.DeepEqual(exported.Manifest.Missing, wantMissing) {
		t.Fatalf("export manifest.missing = %v; want %v", exported.Manifest.Missing, wantMissing)
	}
	if exported.Manifest.Counts.Evidence != 2 {
		t.Fatalf("export manifest counts.evidence = %d; want 2", exported.Manifest.Counts.Evidence)
	}
	if exported.Manifest.Version == 0 || exported.Manifest.ExportedAt == "" {
		t.Fatalf("export manifest lacks version/exported_at: %+v", exported.Manifest)
	}

	_, targetMgr, targetHub := newTransferTarget(t)
	code, body := uploadProjectArchive(t, targetHub, archive)
	if code != http.StatusCreated {
		t.Fatalf("import = %d %s", code, body)
	}
	var imported transferImportAnswer
	if err := json.Unmarshal(body, &imported); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(imported.Manifest.Missing, wantMissing) {
		t.Fatalf("import manifest.missing = %v; want %v (the gap must survive the transfer)", imported.Manifest.Missing, wantMissing)
	}
	if imported.Manifest.Project.ID != sourceProject.ID {
		t.Fatalf("import manifest project id = %q; want %q", imported.Manifest.Project.ID, sourceProject.ID)
	}
	if imported.Project.ID != sourceProject.ID {
		t.Fatalf("imported project id = %q; want %q", imported.Project.ID, sourceProject.ID)
	}
	if imported.Manifest.Counts.Evidence != 2 || imported.Manifest.Counts.Files == 0 {
		t.Fatalf("import manifest counts = %+v", imported.Manifest.Counts)
	}

	got := targetMgr.Get(sourceProject.ID)
	if got == nil {
		t.Fatalf("imported project %s is not registered", sourceProject.ID)
	}
	t.Cleanup(func() { _ = got.Store.Close() })
	// The receiver's ledger still carries both rows; the missing one has no file.
	missingRows := 0
	for _, e := range got.Store.Snapshot().Evidence {
		if e.URI == "in_1/gone.txt" {
			missingRows++
		}
	}
	if missingRows != 1 {
		t.Fatalf("imported ledger has %d rows for in_1/gone.txt; want 1", missingRows)
	}
	if _, err := os.Stat(filepath.Join(got.CaseDir, "in_1", "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("import invented the missing original: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got.CaseDir, "in_1", "proof.txt")); err != nil {
		t.Fatalf("imported readable evidence missing: %v", err)
	}

	// Re-export from the receiver: the recorded gap travels with the project
	// again instead of disappearing after the first round trip.
	rec := httptest.NewRecorder()
	targetHub.exportProject(rec, httptest.NewRequest(http.MethodPost, "/api/projects/"+got.ID+"/export", nil), got.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-export = %d %s", rec.Code, rec.Body.String())
	}
	var again transferExportAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &again); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Manifest.Missing, wantMissing) {
		t.Fatalf("re-export manifest.missing = %v; want %v", again.Manifest.Missing, wantMissing)
	}
}

// docs/07 §3's "导出后篡改包内文件" sample: the archive's own checksum check
// refuses the import, names the changed file, and leaves no new project (nor
// staging scratch) behind. The uploaded archive itself is not rewritten.
func TestProjectImportRejectsTamperedArchiveWithoutNewProject(t *testing.T) {
	_, _, sourceProject, archive, _ := newTransferSource(t)
	entries := readTransferZip(t, archive)
	changed := false
	for i := range entries {
		if entries[i].name == "cases/in_1/proof.txt" {
			// Same length, different bytes: the manifest's size agrees, only the
			// SHA-256 catches the change.
			entries[i].body = []byte("PROOF")
			changed = true
		}
	}
	if !changed {
		t.Fatal("fixture archive has no cases/in_1/proof.txt")
	}
	writeTransferZip(t, archive, entries)
	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	targetData, targetMgr, targetHub := newTransferTarget(t)
	code, body := uploadProjectArchive(t, targetHub, archive)
	if code != http.StatusBadRequest {
		t.Fatalf("tampered import = %d %s; want 400 with the reason", code, body)
	}
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Error, "校验和不符") {
		t.Fatalf("tampered error %q does not name the checksum mismatch", out.Error)
	}
	if !strings.Contains(out.Error, "cases/in_1/proof.txt") {
		t.Fatalf("tampered error %q does not name the changed file", out.Error)
	}
	requireNoImportedProject(t, targetData, sourceProject.ID, targetMgr)
	after, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a rejected import rewrote the uploaded archive")
	}
}

// docs/07 §3's "版本不兼容" sample: the version is refused with both the
// package version and the supported version in the reason; no project is
// created, an unrelated existing project's manifest is untouched, and the
// package file is byte-for-byte unchanged by the rejected import.
func TestProjectImportRejectsUnsupportedVersionWithoutNewProject(t *testing.T) {
	_, _, sourceProject, archive, _ := newTransferSource(t)
	targetData, targetMgr, targetHub := newTransferTarget(t)
	// An unrelated project already on the target must survive the failed import
	// exactly as it was.
	existing, err := targetMgr.Create("已有项目", "keep.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = existing.Store.Close() })
	existingPath := filepath.Join(existing.Dir, project.ManifestFile)
	existingBefore, err := os.ReadFile(existingPath)
	if err != nil {
		t.Fatal(err)
	}

	bumped := bundle.ProjectVersion + 1
	rewriteTransferManifest(t, archive, func(m *bundle.ProjectManifest) { m.Version = bumped })
	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	code, body := uploadProjectArchive(t, targetHub, archive)
	if code != http.StatusBadRequest {
		t.Fatalf("unsupported-version import = %d %s; want 400 with the reason", code, body)
	}
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("项目包版本 %d 不受支持（当前 %d）", bumped, bundle.ProjectVersion)
	if !strings.Contains(out.Error, want) {
		t.Fatalf("version error %q; want it to state %q", out.Error, want)
	}
	requireNoImportedProject(t, targetData, sourceProject.ID, targetMgr)
	if targetMgr.Len() != 1 || targetMgr.Get(existing.ID) != existing {
		t.Fatalf("a rejected import changed the existing project list: %d projects", targetMgr.Len())
	}
	existingAfter, err := os.ReadFile(existingPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(existingBefore, existingAfter) {
		t.Fatal("a rejected import rewrote an existing project's manifest")
	}
	after, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a rejected import rewrote the uploaded archive")
	}
}
