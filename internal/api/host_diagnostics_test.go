package api

// Contract tests for GET /api/nodes/host/diagnostics. The panel is read-only
// and on demand: these tests pin the three layers, the per-layer failure codes,
// the Hub-only scope of the product declaration, and the rule that a failed
// diagnosis never changes the existing host readiness or node view.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
)

// hostDiagExec is a one-AOP-node registry whose local endpoint is a fake Hub.
type hostDiagExec struct {
	endpoint string
	token    string
}

func (hostDiagExec) Name() string { return "host-diag" }

func (hostDiagExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (e hostDiagExec) Nodes() []executor.NodeInfo {
	return []executor.NodeInfo{{ID: "local", Transport: "aop", Endpoint: e.endpoint, Default: true}}
}

func (hostDiagExec) ResolveNode(string) string { return "local" }

func (e hostDiagExec) TerminalEndpoint(id string) (baseURL, token, agent string, ok bool) {
	if strings.TrimSpace(id) != "local" {
		return "", "", "", false
	}
	return e.endpoint, e.token, "local", true
}

// fakeDiagHub answers the two read-only routes. Bodies/statuses are fixed per
// test so each failure shape is explicit.
type fakeDiagHub struct {
	statusCode   int
	statusBody   string
	manifestCode int
	manifestBody string
	statusCalls  int
	manifestHits int
	authHeaders  []string
}

func newFakeDiagHub(t *testing.T, hub *fakeDiagHub) *httptest.Server {
	t.Helper()
	if hub.statusCode == 0 {
		hub.statusCode = http.StatusOK
	}
	if hub.manifestCode == 0 {
		hub.manifestCode = http.StatusOK
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.authHeaders = append(hub.authHeaders, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/cyber.rpc.system.SystemService/GetStatus":
			hub.statusCalls++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(hub.statusCode)
			_, _ = w.Write([]byte(hub.statusBody))
		case r.Method == http.MethodGet && r.URL.Path == "/api/manifest":
			hub.manifestHits++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(hub.manifestCode)
			_, _ = w.Write([]byte(hub.manifestBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newDiagnosticServer(t *testing.T, endpoint string) *Server {
	t.Helper()
	s, _ := newBindingServer(t)
	s.Exec = hostDiagExec{endpoint: endpoint, token: "hub-token"}
	s.LocalHostStatus = func() host.HostStatus {
		return host.HostStatus{Endpoint: endpoint, PID: 4242, Online: true, Ready: true}
	}
	return s
}

func readHostDiagnostics(t *testing.T, s *Server) (hostDiagnosticsResponse, map[string]any) {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/nodes/host/diagnostics", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics: %d %s", rec.Code, rec.Body.String())
	}
	var view hostDiagnosticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("diagnostics body: %v\n%s", err, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("diagnostics raw body: %v", err)
	}
	return view, raw
}

func TestHostDiagnosticsShowsThreeLayers(t *testing.T) {
	hub := &fakeDiagHub{
		// configPath is present on purpose: the panel must never display it.
		statusBody:   `{"status":{"version":"v1.2.3","llmAvailable":true,"llmProvider":"openai","llmModel":"served","llmApiKeyConfigured":true,"configPath":"C:/secret/host.yaml","configLoaded":true,"agents":1,"serverUrl":"http://127.0.0.1:18766"}}`,
		manifestBody: `{"product":"cyber-harness","version":"v1.2.3","capabilities":[{"id":"core","title":"Cyber Harness","version":"1"}],"profiles":[{"id":"cyber-scan","title":"Scan"}]}`,
	}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, raw := readHostDiagnostics(t, s)

	// The three layers are present under their fixed keys.
	for _, key := range []string{"node", "checked_at", "saker", "hub", "manifest", "scan"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("missing top-level layer %q in %v", key, raw)
		}
	}
	if view.Node != "local" {
		t.Fatalf("node = %q", view.Node)
	}
	if !view.Saker.Available || view.Saker.Source != "debug.ReadBuildInfo" || view.Saker.GoVersion == "" {
		t.Fatalf("saker build layer = %+v", view.Saker)
	}
	if !view.Hub.Available || view.Hub.Version != "v1.2.3" || view.Hub.LLMProvider != "openai" {
		t.Fatalf("hub layer = %+v", view.Hub)
	}
	if view.Hub.ConfigLoaded == nil || !*view.Hub.ConfigLoaded {
		t.Fatalf("hub config_loaded = %v, want reported true", view.Hub.ConfigLoaded)
	}
	if !view.Manifest.Available || view.Manifest.Product != "cyber-harness" || view.Manifest.Scope != "hub" {
		t.Fatalf("manifest layer = %+v", view.Manifest)
	}
	if len(view.Manifest.Capabilities) != 1 || view.Manifest.Capabilities[0].ID != "core" {
		t.Fatalf("manifest capabilities = %+v", view.Manifest.Capabilities)
	}
	// The declaration is the Hub's, never the scan's.
	if view.Scan.ManifestAvailable || view.Scan.VersionKnown {
		t.Fatalf("scan scope claimed Hub facts: %+v", view.Scan)
	}
	if !strings.Contains(view.Scan.Note, "scan 节点不提供 /api/manifest") {
		t.Fatalf("scan note = %q", view.Scan.Note)
	}
	// Read-only requests carried the host token, and the token/path never came back.
	if hub.statusCalls != 1 || hub.manifestHits != 1 {
		t.Fatalf("calls = %d status / %d manifest", hub.statusCalls, hub.manifestHits)
	}
	for _, got := range hub.authHeaders {
		if got != "Bearer hub-token" {
			t.Fatalf("Authorization = %q", got)
		}
	}
	body := recBody(t, s)
	for _, leaked := range []string{"host.yaml", "hub-token", "configPath"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("diagnostics leaked %q: %s", leaked, body)
		}
	}
}

func recBody(t *testing.T, s *Server) string {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/nodes/host/diagnostics", nil)
	return rec.Body.String()
}

// A Hub that answers without a version must keep it unknown; the panel shows
// the reason instead of borrowing the Hub's declared build or Saker's.
func TestHostDiagnosticsEmptyVersionStaysUnknown(t *testing.T) {
	hub := &fakeDiagHub{
		statusBody:   `{"status":{"configLoaded":true}}`,
		manifestBody: `{"product":"cyber-harness","version":"v1.2.3"}`,
	}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, _ := readHostDiagnostics(t, s)
	if !view.Hub.Available {
		t.Fatalf("an answered read should stay available: %+v", view.Hub)
	}
	if view.Hub.Version != "" {
		t.Fatalf("version was invented: %q", view.Hub.Version)
	}
	if view.Hub.Problem == nil || view.Hub.Problem.Code != "version_empty" {
		t.Fatalf("hub problem = %+v", view.Hub.Problem)
	}
	if view.Hub.ConfigLoaded == nil || !*view.Hub.ConfigLoaded {
		t.Fatalf("config_loaded was lost: %+v", view.Hub)
	}
	if !view.Manifest.Available || view.Manifest.Version != "v1.2.3" {
		t.Fatalf("manifest layer should be independent: %+v", view.Manifest)
	}
}

func TestHostDiagnosticsClassifiesMissingEndpoint(t *testing.T) {
	hub := &fakeDiagHub{
		statusCode: http.StatusNotFound, statusBody: `{"code":"not_found","message":"no route"}`,
		manifestCode: http.StatusNotFound, manifestBody: "404 page not found",
	}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, _ := readHostDiagnostics(t, s)
	if view.Hub.Available || view.Hub.Problem == nil || view.Hub.Problem.Code != "endpoint_missing" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Available || view.Manifest.Problem == nil || view.Manifest.Problem.Code != "endpoint_missing" {
		t.Fatalf("manifest = %+v", view.Manifest)
	}
	if !strings.Contains(view.Hub.Problem.Reason, "404") {
		t.Fatalf("reason should name the missing interface: %q", view.Hub.Problem.Reason)
	}
}

func TestHostDiagnosticsClassifiesUnauthorized(t *testing.T) {
	hub := &fakeDiagHub{
		statusCode: http.StatusUnauthorized, statusBody: `{"code":"unauthenticated","message":"invalid access key"}`,
		manifestCode: http.StatusUnauthorized, manifestBody: `{"error":"invalid or missing access key"}`,
	}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, _ := readHostDiagnostics(t, s)
	if view.Hub.Problem == nil || view.Hub.Problem.Code != "unauthorized" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Problem == nil || view.Manifest.Problem.Code != "unauthorized" {
		t.Fatalf("manifest = %+v", view.Manifest)
	}
	if !strings.Contains(view.Hub.Problem.Reason, "401") {
		t.Fatalf("reason should mention permission: %q", view.Hub.Problem.Reason)
	}
}

// A diagnosis against a stopped Hub must not disturb the existing readiness
// signal or the node view: the panel is the only thing that changes.
func TestHostDiagnosticsFailureKeepsHostReadiness(t *testing.T) {
	srv := newFakeDiagHub(t, &fakeDiagHub{})
	s := newDiagnosticServer(t, srv.URL)

	before := call(t, s, http.MethodGet, "/api/nodes", nil)
	if before.Code != http.StatusOK {
		t.Fatalf("nodes before: %d %s", before.Code, before.Body.String())
	}
	srv.Close() // the Hub process is gone; the endpoint now refuses connections

	view, _ := readHostDiagnostics(t, s)
	if view.Hub.Available || view.Hub.Problem == nil || view.Hub.Problem.Code != "unreachable" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Problem == nil || view.Manifest.Problem.Code != "unreachable" {
		t.Fatalf("manifest = %+v", view.Manifest)
	}
	if err := s.CheckLocalHost(); err != nil {
		t.Fatalf("dispatch readiness changed after a failed diagnosis: %v", err)
	}
	after := call(t, s, http.MethodGet, "/api/nodes", nil)
	if after.Code != http.StatusOK {
		t.Fatalf("nodes after: %d %s", after.Code, after.Body.String())
	}
	if before.Body.String() != after.Body.String() {
		t.Fatalf("node view changed after a failed diagnosis:\nbefore %s\nafter  %s", before.Body.String(), after.Body.String())
	}
}

func TestHostDiagnosticsMalformedJSON(t *testing.T) {
	hub := &fakeDiagHub{statusBody: `{"status":`, manifestBody: `<html>not json</html>`}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, _ := readHostDiagnostics(t, s)
	if view.Hub.Problem == nil || view.Hub.Problem.Code != "decode_failed" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Problem == nil || view.Manifest.Problem.Code != "decode_failed" {
		t.Fatalf("manifest = %+v", view.Manifest)
	}
}

// A scan-style endpoint (Hub status present, no /api/manifest route) keeps the
// manifest layer unknown and never falls back to the Hub declaration.
func TestHostDiagnosticsScanHasNoManifest(t *testing.T) {
	hub := &fakeDiagHub{
		statusBody:   `{"status":{"version":"v1.2.3","configLoaded":true}}`,
		manifestCode: http.StatusNotFound,
		manifestBody: "404 page not found",
	}
	srv := newFakeDiagHub(t, hub)
	s := newDiagnosticServer(t, srv.URL)

	view, _ := readHostDiagnostics(t, s)
	if !view.Hub.Available || view.Hub.Version != "v1.2.3" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Available || view.Manifest.Problem == nil || view.Manifest.Problem.Code != "endpoint_missing" {
		t.Fatalf("scan manfest must stay unknown: %+v", view.Manifest)
	}
	if view.Manifest.Product != "" || view.Manifest.Scope != "hub" {
		t.Fatalf("manifest must stay attributed to the Hub: %+v", view.Manifest)
	}
	if view.Scan.VersionKnown || view.Scan.ManifestAvailable {
		t.Fatalf("scan scope = %+v", view.Scan)
	}
}

// Without a local AOP host the panel says why, with 200 so the rest of the
// nodes page (and dispatch readiness) is unaffected.
func TestHostDiagnosticsWithoutHostLink(t *testing.T) {
	s, _ := newBindingServer(t)
	s.Exec = auditOnlyExec{}
	s.LocalHostStatus = func() host.HostStatus { return host.HostStatus{PID: 1, Online: true, Ready: true} }

	view, _ := readHostDiagnostics(t, s)
	if view.Hub.Problem == nil || view.Hub.Problem.Code != "host_unavailable" {
		t.Fatalf("hub = %+v", view.Hub)
	}
	if view.Manifest.Problem == nil || view.Manifest.Problem.Code != "host_unavailable" {
		t.Fatalf("manifest = %+v", view.Manifest)
	}
	if !view.Saker.Available {
		t.Fatalf("saker build is local and must stay readable: %+v", view.Saker)
	}
	if err := s.CheckLocalHost(); err != nil {
		t.Fatalf("readiness changed: %v", err)
	}
}

// auditOnlyExec is a registry with a single non-AOP audit node.
type auditOnlyExec struct{}

func (auditOnlyExec) Name() string { return "audit" }

func (auditOnlyExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (auditOnlyExec) Nodes() []executor.NodeInfo {
	return []executor.NodeInfo{{ID: "audit", Transport: "audit", Bin: "cyber-audit", Default: true}}
}

func (auditOnlyExec) ResolveNode(string) string { return "audit" }

func (auditOnlyExec) TerminalEndpoint(string) (string, string, string, bool) {
	return "", "", "", false
}

// The diagnostics read shares one bounded budget; this keeps the 5s contract
// visible in the source even though the timeout path itself is covered at the
// aop layer (a 5s test would slow the suite without testing more).
func TestHostDiagnosticsUsesHostReadBudget(t *testing.T) {
	if hostReadTimeout <= 0 || hostReadTimeout > 10*time.Second {
		t.Fatalf("hostReadTimeout = %s, want a 5s-scale read budget", hostReadTimeout)
	}
}

// A disk build and a saved alias cannot substitute for a missing host report.
func TestHostDiagnosticsDiskAndSavedAreIndependent(t *testing.T) {
	s := newDiagnosticServer(t, "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s.LocalBinaryPaths = func() (string, string) { return exe, "private-config-file-missing" }
	s.SavedModelIdentity = func() (string, string, bool) { return "saved", "alias", true }
	s.ModelSettings = func() (string, string, int) { return "effective", "env", 100 }
	got, raw := readHostDiagnostics(t, s)
	if !got.Disk["hub"].Available || got.Disk["scan"].Available || got.Hub.Version != "" || got.Saved.Model != "alias" || got.Effective.Model != "env" {
		t.Fatal(got)
	}
	body, _ := json.Marshal(raw)
	if strings.Contains(string(body), "private-config-file") {
		t.Fatal("leaked diagnostic path")
	}
}
