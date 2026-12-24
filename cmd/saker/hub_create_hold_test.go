package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/project"
)

func TestCreateOnlyLeavesTheNewProjectStopped(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{})
	t.Cleanup(func() { shutdownKits(h) })

	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example",
		"goal":"拿到边界主机","start":false}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	p := mgr.Get(out["id"].(string))
	if p == nil {
		t.Fatalf("project %v is not in the manager", out["id"])
	}
	if man := readManifest(t, p); !man.Paused || man.PauseKind != project.PauseKindNotStarted {
		t.Fatalf("manifest paused=%v kind=%q; 只创建 must persist the not_started pause",
			man.Paused, man.PauseKind)
	}
	k := h.kits[p.ID]
	if k == nil || k.dec == nil {
		t.Fatal("create did not attach a runtime with a decider")
	}
	if !k.dec.Paused() {
		t.Fatal("the decider of a 只创建 project is armed; a journal sweep can start a round")
	}
	if runs := p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("只创建 produced %d run(s): %+v", len(runs), runs)
	}
	if a := p.Store.CommanderAttention(); len(a.Reasons) == 0 {
		t.Fatal("the endpoint goal is no longer pending attention; the first round would start blind")
	}
	body := boardBody(t, k)
	if !strings.Contains(body, `"project_pause_kind":"not_started"`) {
		t.Fatalf("board does not report the creation pause: %s", body)
	}
	if !strings.Contains(body, `"reason_code":"paused_not_started"`) {
		t.Fatalf("resume action does not name the creation pause: %s", body)
	}
	if strings.Contains(body, `"reason_code":"paused_unrecorded"`) ||
		strings.Contains(body, `"reason_code":"paused_manual"`) {
		t.Fatalf("the creation pause was attributed to a cause it does not have: %s", body)
	}

	rec := httptest.NewRecorder()
	k.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/project/resume", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("resume = %d %s", rec.Code, rec.Body.String())
	}
	if p.IsPaused() || k.dec.Paused() {
		t.Fatalf("resume left manifest paused=%v decider paused=%v", p.IsPaused(), k.dec.Paused())
	}
}

func TestCreateAndStartLeavesTheProjectLive(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{})
	t.Cleanup(func() { shutdownKits(h) })

	code, out := postProject(t, h, `{"name":"Acme","scope":"acme.example",
		"goal":"拿到边界主机","start":true}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	p := mgr.Get(out["id"].(string))
	if man := readManifest(t, p); man.Paused || man.PauseKind != "" {
		t.Fatalf("manifest paused=%v kind=%q; 创建并开始 must not persist a pause",
			man.Paused, man.PauseKind)
	}
	k := h.kits[p.ID]
	if k == nil || k.dec == nil {
		t.Fatal("create did not attach a runtime with a decider")
	}
	if k.dec.Paused() {
		t.Fatal("创建并开始 attached a paused decider; the first round can never start")
	}
	if a := p.Store.CommanderAttention(); len(a.Reasons) == 0 {
		t.Fatal("the endpoint goal was consumed before any round could read it")
	}
}
