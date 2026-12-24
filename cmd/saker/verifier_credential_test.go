package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestVerifierReadOnlyCredentialReachesOnlyTheReadSurface(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("review-read", "")
	if err != nil {
		t.Fatal(err)
	}

	intent, err := p.Store.CreateIntent(model.Intent{Title: "被复核的意图"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: intent.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	runs := filepath.Join(p.Dir, "runs")
	if err := os.MkdirAll(runs, 0o755); err != nil {
		t.Fatal(err)
	}
	journal := fmt.Sprintf(`{"v":%d,"kind":"tool_result","call_id":"call_1","raw":{"tool_result":{"output":[{"text":{"text":"200 OK"}}]}}}`, executor.JournalSchemaVersion) + "\n"
	if err := os.WriteFile(filepath.Join(runs, run.ID+".jsonl"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	supportRun, err := p.Store.AddRun(model.Run{Purpose: "verifier", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runs, supportRun.ID+".jsonl"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}

	rel := filepath.Join(intent.ID, "proof.html")
	src := filepath.Join(p.CaseDir, rel)
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("HTTP/1.1 200 OK\nadmin visible"), 0o644); err != nil {
		t.Fatal(err)
	}
	preserved, err := evidence.Preserve(p.CaseDir, src)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := p.Store.AddEvidence(model.Evidence{
		RunID: run.ID, IntentID: intent.ID, Name: "proof.html",
		Size: preserved.Size, URI: filepath.ToSlash(rel), Digest: preserved.Digest,
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := p.Store.AddFact(model.Fact{
		IntentID: intent.ID, Kind: "vuln", Title: "/admin 越权",
		Summary: "普通用户可读订单", Doc: "GET /admin (Cookie uid=2) → 200",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := api.New(p.Store, nil, p.Dir, p.CaseDir)
	mux := http.NewServeMux()
	srv.Register(mux)
	registry := collab.NewRegistry(time.Hour)
	h := &hub{mgr: mgr, cfg: hubConfig{Collab: registry}, kits: map[string]*kit{p.ID: {proj: p, srv: srv, mux: mux}}}

	token, err := registry.IssueReadOnly(p.ID, "r_verify")
	if err != nil {
		t.Fatal(err)
	}
	handler := newConsoleAuth("console-token", registry).wrap(h)

	do := func(method, token, path string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	prefix := "/p/" + p.ID + "/api"

	for _, path := range []string{
		prefix + "/facts",
		prefix + "/facts/" + f.ID,
		prefix + "/facts/" + f.ID + "/history",
		prefix + "/evidence",
		prefix + "/evidence/" + ev.ID,
		prefix + "/runs/" + run.ID + "/events",
	} {
		if code, body := do(http.MethodGet, token, path); code != http.StatusOK {
			t.Errorf("review GET %s = %d %q, want 200", path, code, body)
		}
	}

	for _, path := range []string{
		prefix + "/reviews",
		prefix + "/board",
		prefix + "/intents",
		prefix + "/messages",
		prefix + "/runs",
		prefix + "/runs/" + run.ID + "/output",
		prefix + "/runs/" + run.ID + "/context",
		prefix + "/runs/" + supportRun.ID + "/events",
		prefix + "/goals",
	} {
		if code, body := do(http.MethodGet, token, path); code != http.StatusNotFound {
			t.Errorf("review GET %s = %d %q, want 404", path, code, body)
		}
	}

	for _, c := range []struct{ method, path string }{
		{http.MethodPost, prefix + "/facts/" + f.ID + "/verify"},
		{http.MethodPost, prefix + "/intents"},
		{http.MethodPost, prefix + "/messages"},
		{http.MethodPut, prefix + "/state"},
	} {
		if code, body := do(c.method, token, c.path); code != http.StatusNotFound {
			t.Errorf("review %s %s = %d %q, want 404", c.method, c.path, code, body)
		}
	}

	if code, body := do(http.MethodGet, token, "/p/p-other/api/facts"); code != http.StatusNotFound {
		t.Errorf("review GET another project = %d %q, want 404", code, body)
	}
	if code, body := do(http.MethodGet, token, "/api/facts"); code != http.StatusNotFound {
		t.Errorf("review GET instance-level facts = %d %q, want 404", code, body)
	}

	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/agent/" + p.ID + "/api/messages"},
		{http.MethodGet, "/agent/" + p.ID + "/api/facts"},
	} {
		if code, body := do(c.method, token, c.path); code != http.StatusUnauthorized {
			t.Errorf("review %s %s = %d %q, want 401", c.method, c.path, code, body)
		}
	}

	registry.RevokeRun("r_verify")
	if code, body := do(http.MethodGet, token, prefix+"/facts"); code != http.StatusUnauthorized {
		t.Errorf("revoked review credential = %d %q, want 401", code, body)
	}
}
