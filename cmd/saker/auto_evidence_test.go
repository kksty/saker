package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func autoEvidenceInfo(t *testing.T, h *hub, p *project.Project) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(mustJSON(t, h.info(p)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProjectInfoPublishesAutoEvidenceOverrideAndEffectiveValue(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 7, NoDecider: true})
	p, err := mgr.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}

	out := autoEvidenceInfo(t, h, p)
	if out["auto_evidence_limit"] != nil || out["auto_evidence_limit_effective"] != float64(7) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceInstance {
		t.Fatalf("inherited project info = %v; want null / 7 / instance", out)
	}

	code, out := putProjectSettings(t, h, p.ID, `{"auto_evidence_limit":0}`)
	if code != http.StatusOK {
		t.Fatalf("set zero = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != float64(0) || out["auto_evidence_limit_effective"] != float64(0) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceProject {
		t.Fatalf("zero response = %v; want 0 / 0 / project", out)
	}
	if v, ok := mgr.Get(p.ID).AutoEvidenceLimitOverride(); !ok || v != 0 {
		t.Fatalf("live auto_evidence_limit = %d, %v; want 0, true", v, ok)
	}
	if got := mgr.Get(p.ID).ScopeText(); got != "acme.example" {
		t.Fatalf("an auto-evidence-only save cleared the scope: %q", got)
	}

	code, out = putProjectSettings(t, h, p.ID, `{"auto_evidence_limit":3}`)
	if code != http.StatusOK || out["auto_evidence_limit"] != float64(3) || out["auto_evidence_limit_effective"] != float64(3) {
		t.Fatalf("set three = %d %v; want 3 / 3", code, out)
	}

	code, out = putProjectSettings(t, h, p.ID, `{"round_timeout":"10m"}`)
	if code != http.StatusOK {
		t.Fatalf("timeout-only save = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != float64(3) || out["auto_evidence_limit_effective"] != float64(3) || out["round_timeout"] != "10m" {
		t.Fatalf("omitted auto_evidence_limit changed: %v", out)
	}

	for _, body := range []string{`{"auto_evidence_limit":-1}`, `{"auto_evidence_limit":"two"}`, `{"auto_evidence_limit":1.5}`} {
		code, out := putProjectSettings(t, h, p.ID, body)
		if code != http.StatusBadRequest {
			t.Fatalf("%s = %d %v, want 400", body, code, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "auto_evidence_limit") {
			t.Fatalf("%s error = %q, want it to name auto_evidence_limit", body, msg)
		}
		if v, ok := mgr.Get(p.ID).AutoEvidenceLimitOverride(); !ok || v != 3 {
			t.Fatalf("%s changed the live override: %d, %v", body, v, ok)
		}
	}

	code, out = putProjectSettings(t, h, p.ID, `{"auto_evidence_limit":null}`)
	if code != http.StatusOK {
		t.Fatalf("clear auto_evidence_limit = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != nil || out["auto_evidence_limit_effective"] != float64(7) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceInstance {
		t.Fatalf("cleared response = %v; want null / 7 / instance", out)
	}
	if _, ok := mgr.Get(p.ID).AutoEvidenceLimitOverride(); ok {
		t.Fatal("cleared auto_evidence_limit survived in the manifest")
	}
	if out["round_timeout"] != "10m" {
		t.Fatalf("omitted round_timeout changed while clearing auto_evidence_limit: %v", out)
	}

	if code, out := putProjectSettings(t, h, p.ID, `{"auto_evidence_limit":4}`); code != http.StatusOK {
		t.Fatalf("set four = %d %v", code, out)
	}
	reopened, err := project.Open(mgr.Root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if v, ok := again.AutoEvidenceLimitOverride(); !ok || v != 4 {
		t.Fatalf("reopened auto_evidence_limit = %d, %v; want 4, true", v, ok)
	}
	if v, ok := again.MaxRunsOverride(); ok {
		t.Fatalf("reopened max_runs = %d, want inherited", v)
	}
	if got := again.RoundTimeoutRaw(); got != "10m" {
		t.Fatalf("reopened round_timeout = %q; want 10m", got)
	}
}

func TestProjectIndexPublishesInstanceMaxEvidence(t *testing.T) {
	h, _ := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 9, NoDecider: true})
	rec := httptest.NewRecorder()
	h.serveProjects(rec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("project index = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		MaxEvidence int           `json:"max_evidence"`
		Projects    []projectInfo `json:"projects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.MaxEvidence != 9 {
		t.Fatalf("max_evidence = %d, want instance 9", out.MaxEvidence)
	}
}

func TestCreateProjectAutoEvidenceLimitInheritZeroPositiveAndInvalid(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 7, NoDecider: true})
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example","auto_evidence_limit":2}`)
	if code != http.StatusCreated {
		t.Fatalf("create with limit = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != float64(2) || out["auto_evidence_limit_effective"] != float64(2) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceProject {
		t.Fatalf("created project reports %v; want 2 / 2 / project", out)
	}
	p := mgr.Get(out["id"].(string))
	if p == nil {
		t.Fatalf("project %v is not in the manager", out["id"])
	}
	man := readManifest(t, p)
	if man.AutoEvidenceLimit == nil || *man.AutoEvidenceLimit != 2 {
		t.Fatalf("manifest auto_evidence_limit = %v; want 2", man.AutoEvidenceLimit)
	}

	code, out = postProject(t, h, `{"name":"Zero","scope":"zero.example","auto_evidence_limit":0}`)
	if code != http.StatusCreated {
		t.Fatalf("create with zero = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != float64(0) || out["auto_evidence_limit_effective"] != float64(0) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceProject {
		t.Fatalf("zero project reports %v; want 0 / 0 / project", out)
	}
	zero := mgr.Get(out["id"].(string))
	if z := readManifest(t, zero).AutoEvidenceLimit; z == nil || *z != 0 {
		t.Fatalf("manifest zero limit = %v; want explicit 0", z)
	}

	code, out = postProject(t, h, `{"name":"Inherit","scope":"inherit.example"}`)
	if code != http.StatusCreated {
		t.Fatalf("create without limit = %d %v", code, out)
	}
	if out["auto_evidence_limit"] != nil || out["auto_evidence_limit_effective"] != float64(7) || out["auto_evidence_limit_source"] != model.EvidenceLimitSourceInstance {
		t.Fatalf("inherited project reports %v; want null / 7 / instance", out)
	}
	inherited := mgr.Get(out["id"].(string))
	if raw := manifestBytes(t, inherited); strings.Contains(raw, `"auto_evidence_limit"`) {
		t.Fatalf("omitted auto_evidence_limit was written: %s", raw)
	}

	before := len(mgr.All())
	for _, body := range []string{
		`{"scope":"acme.example","auto_evidence_limit":-1}`,
		`{"scope":"acme.example","auto_evidence_limit":"two"}`,
		`{"scope":"acme.example","auto_evidence_limit":1.5}`,
	} {
		code, out := postProject(t, h, body)
		if code != http.StatusBadRequest {
			t.Fatalf("%s = %d %v; want 400", body, code, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "auto_evidence_limit") {
			t.Fatalf("%s error = %q, want it to name auto_evidence_limit", body, msg)
		}
		if got := len(mgr.All()); got != before {
			t.Fatalf("%s: projects went %d → %d; a rejected limit left a project behind", body, before, got)
		}
	}
}

func TestCreateProjectAutoEvidenceLimitWriteFailureRollsBack(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 7, NoDecider: true})
	restore := project.SetManifestCommitForTests(func(_ *project.Project, _ func() error) error {
		return os.ErrPermission
	})
	defer restore()
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example","auto_evidence_limit":2}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("create with blocked manifest write = %d %v; want 500", code, out)
	}
	if out["code"] != "project_create_failed" {
		t.Fatalf("error code = %v; want project_create_failed", out["code"])
	}
	if len(mgr.All()) != 0 {
		t.Fatalf("a failed create left projects behind: %+v", mgr.All())
	}
	if len(h.kits) != 0 {
		t.Fatalf("a failed create attached a runtime: %v", h.kits)
	}
}

func TestUpdateProjectAutoEvidenceLimitIsOneAtomicWriteAndRollsBack(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 7, RoundTimeout: 15 * time.Minute, NoDecider: true})
	p, err := mgr.Create("settings", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	commits := 0
	restore := project.SetManifestCommitForTests(func(_ *project.Project, commit func() error) error {
		commits++
		return commit()
	})
	code, out := putProjectSettings(t, h, p.ID, `{"max_runs":2,"round_timeout":"10m","auto_evidence_limit":5}`)
	restore()
	if code != http.StatusOK {
		t.Fatalf("save = %d %v; want 200", code, out)
	}
	if commits != 1 {
		t.Fatalf("manifest committed %d times, want 1: all three settings belong to one write", commits)
	}
	if out["max_runs"] != float64(2) || out["round_timeout"] != "10m" || out["auto_evidence_limit"] != float64(5) || out["auto_evidence_limit_effective"] != float64(5) {
		t.Fatalf("response = %v; want 2 / 10m / 5 / 5", out)
	}
	live := mgr.Get(p.ID)
	if v, ok := live.AutoEvidenceLimitOverride(); !ok || v != 5 {
		t.Fatalf("live auto_evidence_limit = %d, %v; want 5, true", v, ok)
	}

	path := filepath.Join(p.Dir, project.ManifestFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	code, out = putProjectSettings(t, h, p.ID, `{"max_runs":3,"auto_evidence_limit":2}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("save with blocked manifest write = %d %v; want 500", code, out)
	}
	if out["code"] != "project_settings_write_failed" {
		t.Fatalf("error code = %v; want project_settings_write_failed", out["code"])
	}
	if v, ok := live.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("live max_runs after failed save = %d, %v; want 2, true", v, ok)
	}
	if v, ok := live.AutoEvidenceLimitOverride(); !ok || v != 5 {
		t.Fatalf("live auto_evidence_limit after failed save = %d, %v; want 5, true", v, ok)
	}
	if got := live.RoundTimeoutRaw(); got != "10m" {
		t.Fatalf("live round_timeout after failed save = %q; want 10m", got)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("failed save rewrote project.json:\n before=%s\n after =%s", before, after)
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	reopened, err := project.Open(mgr.Root)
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
	if v, ok := again.AutoEvidenceLimitOverride(); !ok || v != 5 {
		t.Fatalf("reopened auto_evidence_limit = %d, %v; want 5, true", v, ok)
	}
}

func TestUpdateProjectAutoEvidenceLimitRejectsInvalidWithoutApplyingOtherFields(t *testing.T) {
	for _, body := range []string{
		`{"max_runs":2,"auto_evidence_limit":-1}`,
		`{"max_runs":2,"auto_evidence_limit":1.5}`,
		`{"max_runs":2,"auto_evidence_limit":"2"}`,
		`{"auto_evidence_limit":2,"round_timeout":"bad-duration"}`,
	} {
		t.Run(body, func(t *testing.T) {
			h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 7, NoDecider: true})
			p, err := mgr.Create("settings", "original")
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			h.updateProject(rec, httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body)), p.ID)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			reopened, err := project.Open(mgr.Root)
			if err != nil {
				t.Fatal(err)
			}
			got := reopened.Get(p.ID)
			if got == nil {
				t.Fatal("project missing after rejected save")
			}
			t.Cleanup(func() { _ = got.Store.Close() })
			if _, ok := got.MaxRunsOverride(); ok {
				t.Fatal("rejected settings changed max_runs")
			}
			if _, ok := got.AutoEvidenceLimitOverride(); ok {
				t.Fatal("rejected settings changed auto_evidence_limit")
			}
			if got.RoundTimeoutRaw() != "" || got.ScopeText() != "original" {
				t.Fatalf("rejected settings changed scope/timeout: scope=%q timeout=%q", got.ScopeText(), got.RoundTimeoutRaw())
			}
		})
	}
}

func TestAttachWiresInstanceAutoEvidenceDefault(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, MaxEvidence: 6, NoDecider: true})
	p, err := mgr.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	k := h.attach(p)
	if k == nil || k.srv == nil || k.srv.Ingest == nil {
		t.Fatal("attach did not build the ingest wiring")
	}
	if k.srv.Ingest.MaxEvidence != 6 || k.srv.Ingest.EvidenceLimitSource != model.EvidenceLimitSourceInstance {
		t.Fatalf("ingest default = %d/%q, want 6/instance", k.srv.Ingest.MaxEvidence, k.srv.Ingest.EvidenceLimitSource)
	}
}
