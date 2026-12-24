package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestScopeIsFreeTextAndNeverValidated(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	scope := "目标主站及同单位相关资产（子域/IP 以现场发现为准）\n" +
		"过程中新增的站点以操作员下发为准；不做破坏性操作\n" +
		"not-a-url / 10.0.0.0/24 / 任意中文"
	p, err := m.Create("free scope", scope)
	if err != nil {
		t.Fatalf("free-text scope was rejected: %v", err)
	}
	if p.Scope != scope {
		t.Fatalf("scope was normalized: %q", p.Scope)
	}
	if err := m.SetScope(p.ID, "改成只测 a.example 和 b.example"); err != nil {
		t.Fatalf("updating the boundary was rejected: %v", err)
	}
	if m.Get(p.ID).Scope != "改成只测 a.example 和 b.example" {
		t.Fatal("scope update was not stored verbatim")
	}
}

func TestProjectPauseSurvivesReopenUntilExplicitResume(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("paused", "scope")
	if err != nil {
		t.Fatal(err)
	}
	if err = p.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p = m.Get(p.ID)
	if !p.IsPaused() {
		t.Fatal("restart silently resumed project")
	}
	if err = p.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if m.Get(p.ID).IsPaused() {
		t.Fatal("explicit resume was not persisted")
	}
}

func TestPauseKindPersistsAcrossRestartAndPlainPause(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("commander stop", "scope")
	if err != nil {
		t.Fatal(err)
	}
	if k := p.PauseKindOf(); k != "" {
		t.Fatalf("a new project has pause kind %q, want empty", k)
	}
	if err := p.SetPausedWithKind(true, "commander_standby"); err != nil {
		t.Fatal(err)
	}

	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p = m.Get(p.ID)
	if !p.IsPaused() || p.PauseKindOf() != "commander_standby" {
		t.Fatalf("reopened pause = %v kind %q, want paused commander_standby", p.IsPaused(), p.PauseKindOf())
	}
	if err := p.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p = m.Get(p.ID)
	if k := p.PauseKindOf(); k != "commander_standby" {
		t.Fatalf("plain pause rewrote pause kind to %q", k)
	}

	if err := p.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p = m.Get(p.ID)
	if p.IsPaused() || p.PauseKindOf() != "" {
		t.Fatalf("resume left paused=%v kind=%q", p.IsPaused(), p.PauseKindOf())
	}
	if err := p.SetPausedWithKind(true, "completion_standby"); err != nil {
		t.Fatal(err)
	}
	m, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if k := m.Get(p.ID).PauseKindOf(); k != "completion_standby" {
		t.Fatalf("explicit cause after reopen = %q, want completion_standby", k)
	}
}

func TestProjectDirectoryIDIsOpaqueAndIndependentOfName(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := "61.133.196.36 与 http://www.nx.example/ 门户外网评估"
	a, err := m.Create(name, "scope")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != name {
		t.Fatalf("display name = %q, want the operator's name verbatim", a.Name)
	}
	if !regexp.MustCompile(`^p-[a-z2-7]{6}$`).MatchString(a.ID) {
		t.Fatalf("directory id %q is not an opaque p-xxxxxx token", a.ID)
	}
	b, err := m.Create("same name", "scope")
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.Create("same name", "scope")
	if err != nil {
		t.Fatal(err)
	}
	if b.ID == c.ID || b.Dir == c.Dir {
		t.Fatalf("same-named projects share an address: %q / %q", b.ID, c.ID)
	}
}

func TestCreateKeepsLedgersApart(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.Create("Acme Web", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create("Beta", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ID) != 8 || !strings.HasPrefix(a.ID, "p-") {
		t.Fatalf("id = %q, want the short opaque p-xxxxxx directory id", a.ID)
	}
	if strings.Contains(a.ID, "acme") {
		t.Fatalf("id = %q, want the name kept out of the directory address", a.ID)
	}
	if _, err := a.Store.AddFact(model.Fact{Title: "only in acme", Kind: "vuln"}); err != nil {
		t.Fatal(err)
	}
	if got := len(b.Store.Snapshot().Facts); got != 0 {
		t.Fatalf("beta sees %d facts, want 0", got)
	}
	if a.CaseDir == b.CaseDir {
		t.Fatalf("projects share a workspace: %s", a.CaseDir)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, ManifestFile)); err != nil {
		t.Fatalf("manifest not written: %v", err)
	}
	if _, err := os.Stat(a.CaseDir); err != nil {
		t.Fatalf("workspace not created: %v", err)
	}

	m2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.All()) != 2 {
		t.Fatalf("reopened %d projects, want 2", len(m2.All()))
	}
	again := m2.Get(a.ID)
	if again == nil {
		t.Fatalf("project %s lost on reopen", a.ID)
	}
	if again.Name != "Acme Web" || again.Scope != "acme.example" {
		t.Fatalf("manifest not restored: %+v", again.Manifest)
	}
	if got := len(again.Store.Snapshot().Facts); got != 1 {
		t.Fatalf("facts after reopen = %d, want 1", got)
	}
}

func TestMaxRunsOverridePersists(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.MaxRunsOverride(); ok {
		t.Fatal("a new project has an override, want inherit")
	}
	two := 2
	if err := m.SetMaxRuns(p.ID, &two); err != nil {
		t.Fatal(err)
	}

	m2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	again := m2.Get(p.ID)
	if v, ok := again.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("override after reopen = %d, %v; want 2, true", v, ok)
	}

	if err := m2.SetMaxRuns(p.ID, nil); err != nil {
		t.Fatal(err)
	}
	m3, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m3.Get(p.ID).MaxRunsOverride(); ok {
		t.Fatal("cleared override survived the restart")
	}
}

func TestLegacyVerifyAutoManifestIsParsedAndIgnored(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.Dir, ManifestFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["verify_auto"] = true
	edited, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.Store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(root)
	if err != nil {
		t.Fatalf("a manifest with the retired verify_auto must still load: %v", err)
	}
	got := reopened.Get(p.ID)
	if got == nil {
		t.Fatal("project disappeared after reload")
	}
	if got.VerifyAuto == nil || !*got.VerifyAuto {
		t.Fatalf("retired verify_auto did not survive the reload: %+v", got.VerifyAuto)
	}

	if err := reopened.SetScope(p.ID, "still here"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(after, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["verify_auto"] != true {
		t.Fatalf("legacy verify_auto was rewritten by an unrelated save: %v", saved["verify_auto"])
	}
}

func TestCreateDedupesIDs(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.Create("dup", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create("dup", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("two projects got one id: %s", a.ID)
	}
	if a.Dir == b.Dir {
		t.Fatalf("two projects share a directory: %s", a.Dir)
	}
}

func TestOpenSkipsDirectoryWithoutManifest(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "restored")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(d, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Title: "restored fact"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	seed, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if seed.Get("restored") != nil {
		t.Fatal("a directory without a manifest was adopted on the first open")
	}

	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if m.Get("restored") != nil {
		t.Fatal("a directory without project.json was served as a project")
	}
	skipped, ok := m.SkippedProject("restored")
	if !ok {
		t.Fatalf("the half-made directory is not reported in Skipped: %+v", m.Skipped())
	}
	if !strings.Contains(skipped.Err, ManifestFile) {
		t.Fatalf("skip reason does not name %s: %q", ManifestFile, skipped.Err)
	}
	if _, err := os.Stat(filepath.Join(d, ManifestFile)); !os.IsNotExist(err) {
		t.Fatalf("the load path wrote a manifest into the incomplete directory: %v", err)
	}
	st, err = store.Open(filepath.Join(d, "ledger.sqlite"))
	if err != nil {
		t.Fatalf("the skipped ledger is no longer readable: %v", err)
	}
	defer st.Close()
	if got := len(st.Snapshot().Facts); got != 1 {
		t.Fatalf("facts = %d, want the original 1", got)
	}

	good, err := m.Create("正常项目", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := good.Store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Get(good.ID) == nil {
		t.Fatal("the healthy project disappeared next to a skipped directory")
	}
}

func TestOpenSkipsProjectWithoutSQLiteWithoutCreatingEmptyLedger(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "old")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"version":10,"facts":[]}`)
	path := filepath.Join(dir, "ledger.json")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	mgr, err := Open(root)
	if err != nil {
		t.Fatalf("a project without a SQLite ledger must not stop the instance: %v", err)
	}
	if mgr.Len() != 0 {
		t.Fatalf("loaded = %d, want 0: the old project has no SQLite ledger", mgr.Len())
	}
	if skipped := mgr.Skipped(); len(skipped) != 1 || skipped[0].ID != "old" {
		t.Fatalf("skipped = %+v, want the old directory", skipped)
	}
	if _, err := os.Stat(filepath.Join(dir, "ledger.sqlite")); !os.IsNotExist(err) {
		t.Fatal("empty replacement created")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(original) {
		t.Fatal("old project changed")
	}
}

func TestManifestHasNoPremisePolicyKey(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("policy-free", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.Dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if _, ok := manifest["premise_policy"]; ok {
		t.Fatalf("a fresh manifest still writes premise_policy: %v", manifest)
	}
	manifest["premise_policy"] = "verified_only"
	legacy, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.Dir, ManifestFile)
	if err := os.WriteFile(path, legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatalf("a legacy manifest must still load: %v", err)
	}
	if reopened.Get(p.ID) == nil {
		t.Fatal("legacy project was not loaded")
	}
	if err := reopened.SetScope(p.ID, "still here"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(after, &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved["premise_policy"]; ok {
		t.Fatalf("the save rewrote premise_policy instead of dropping it: %v", saved)
	}
}
