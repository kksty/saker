package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/vulnlib"
)

func TestCreateProjectOptionsApplyBeforeAttach(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, RoundTimeout: 15 * time.Minute, NoDecider: true})
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example","goal":"拿到边界主机",
		"max_runs":2,"round_timeout":"10m"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	if out["max_runs"] != float64(2) ||
		out["max_runs_effective"] != float64(2) || out["round_timeout"] != "10m" {
		t.Fatalf("created project reports %v; want 2 / 10m", out)
	}

	id, _ := out["id"].(string)
	p := mgr.Get(id)
	if p == nil {
		t.Fatalf("project %q is not in the manager", id)
	}
	man := readManifest(t, p)
	if man.MaxRuns == nil || *man.MaxRuns != 2 {
		t.Fatalf("manifest max_runs = %v; want 2", man.MaxRuns)
	}
	if man.RoundTimeout != "10m" {
		t.Fatalf("manifest round_timeout = %q; want 10m", man.RoundTimeout)
	}

	k := h.kits[id]
	if k == nil {
		t.Fatal("create did not attach the project")
	}
	if got := h.commanderRoundTimeout(p); got != 10*time.Minute {
		t.Fatalf("commander round timeout = %s; want 10m", got)
	}
}

func TestCreateProjectRoundTimeoutZeroIsUnlimited(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{RoundTimeout: 15 * time.Minute, NoDecider: true})
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example","round_timeout":"0"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	p := mgr.Get(out["id"].(string))
	if got := readManifest(t, p).RoundTimeout; got != "0" {
		t.Fatalf("manifest round_timeout = %q; want \"0\"", got)
	}
	if got := h.commanderRoundTimeout(p); got != 0 {
		t.Fatalf("commander round timeout = %s; want unlimited", got)
	}
}

func TestCreateProjectWithoutOptionsIsUnchanged(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, RoundTimeout: 15 * time.Minute, NoDecider: true})
	baseline, err := mgr.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	created := mgr.Get(out["id"].(string))
	if created == nil {
		t.Fatalf("project %v is not in the manager", out["id"])
	}
	if a, b := manifestBytes(t, baseline), manifestBytes(t, created); a != b {
		t.Fatalf("manifest differs from a plain create:\n baseline=%s\n created =%s", a, b)
	}
	for _, key := range []string{`"max_runs"`, `"round_timeout"`} {
		if strings.Contains(manifestBytes(t, created), key) {
			t.Fatalf("an omitted option was written as %s; inherit must stay absent", key)
		}
	}
	if out["max_runs"] != nil || out["max_runs_effective"] != float64(3) {
		t.Fatalf("no override reports %v; want null / instance 3", out)
	}
	k := h.kits[created.ID]
	if k == nil {
		t.Fatal("create did not attach the project")
	}
}

func TestCreateProjectRejectsBadOptionsWithoutCreating(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, NoDecider: true})
	before := len(mgr.All())
	for _, c := range []struct{ name, body, want string }{
		{"round_timeout not a duration", `{"scope":"acme.example","round_timeout":"nope"}`, "round_timeout"},
		{"round_timeout negative", `{"scope":"acme.example","round_timeout":"-5m"}`, "round_timeout"},
		{"max_runs negative", `{"scope":"acme.example","max_runs":-1}`, "max_runs"},
		{"max_runs not an integer", `{"scope":"acme.example","max_runs":"two"}`, "max_runs"},
	} {
		code, out := postProject(t, h, c.body)
		if code != http.StatusBadRequest {
			t.Fatalf("%s: create = %d %v; want 400", c.name, code, out)
		}
		msg, _ := out["error"].(string)
		if !strings.Contains(msg, c.want) {
			t.Fatalf("%s: error %q does not name %s", c.name, msg, c.want)
		}
		if got := len(mgr.All()); got != before {
			t.Fatalf("%s: projects went %d → %d; a rejected option left one behind", c.name, before, got)
		}
		if len(h.kits) != 0 {
			t.Fatalf("%s: a runtime was attached for a refused project", c.name)
		}
	}
	if code, out := postProject(t, h, `{"scope":"acme.example","round_timeout":"10m","max_runs":1}`); code != http.StatusCreated {
		t.Fatalf("valid create = %d %v", code, out)
	}
}

func createOptionsHub(t *testing.T, cfg hubConfig) (*hub, *project.Manager) {
	t.Helper()
	dir, err := os.MkdirTemp("", "saker-create-options-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Nodes == nil {
		cfg.Nodes = &node.Registry{}
	}
	return &hub{
		cfg:           cfg,
		mgr:           mgr,
		ctx:           ctx,
		vulns:         lib,
		kits:          map[string]*kit{},
		auxiliaryGate: executor.NewGate(1),
	}, mgr
}

func postProject(t *testing.T, h *hub, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.serveProjects(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	return w.Code, out
}

func readManifest(t *testing.T, p *project.Project) project.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.Dir, project.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var m project.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest is not JSON: %v", err)
	}
	return m
}

func manifestBytes(t *testing.T, p *project.Project) string {
	t.Helper()
	m := readManifest(t, p)
	m.ID = ""
	m.Created = time.Time{}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
