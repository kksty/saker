package aop

// Contract tests for the on-demand host diagnostics. The two reads are not in
// the vendored type gate, so these tests pin the minimal document shape and the
// failure classification: a Hub build without the route, without permission, an
// empty version and a malformed answer must each be distinguishable, and none
// of them may turn into a guessed version or a leaked configuration path.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// diagnosticHub is a fake Hub for the two read-only routes. statusStatus /
// manifestStatus default to 200; the bodies are raw so a test can pin both the
// happy shape and the malformed cases.
type diagnosticHub struct {
	statusStatus   int
	statusBody     string
	manifestStatus int
	manifestBody   string
	statusDelay    time.Duration

	statusCalled   bool
	manifestCalled bool
	statusRequest  map[string]any
	authorizations []string
	contentTypes   []string
	protocols      []string
}

func newDiagnosticHub() *diagnosticHub {
	return &diagnosticHub{statusStatus: http.StatusOK, manifestStatus: http.StatusOK}
}

func fakeDiagnosticHub(t *testing.T, hub *diagnosticHub) (*httptest.Server, *Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.authorizations = append(hub.authorizations, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/cyber.rpc.system.SystemService/GetStatus":
			hub.statusCalled = true
			hub.contentTypes = append(hub.contentTypes, r.Header.Get("Content-Type"))
			hub.protocols = append(hub.protocols, r.Header.Get("Connect-Protocol-Version"))
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("GetStatus request body: %v", err)
			}
			hub.statusRequest = body
			if hub.statusDelay > 0 {
				time.Sleep(hub.statusDelay)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(hub.statusStatus)
			_, _ = w.Write([]byte(hub.statusBody))
		case r.Method == http.MethodGet && r.URL.Path == "/api/manifest":
			hub.manifestCalled = true
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(hub.manifestStatus)
			_, _ = w.Write([]byte(hub.manifestBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, New(srv.URL, "hub-token")
}

func TestSystemStatusReadsHubSelfReport(t *testing.T) {
	hub := newDiagnosticHub()
	// config_path is the one field that must never reach the console. It is in
	// the document so the test proves the reduction drops it.
	hub.statusBody = `{"status":{"version":"v1.2.3","llmAvailable":true,"llmProvider":"openai","llmModel":"served","llmApiKeyConfigured":true,"configPath":"C:/secret/host.yaml","configLoaded":true,"agents":2,"serverUrl":"http://127.0.0.1:18766"}}`
	_, client := fakeDiagnosticHub(t, hub)

	status, err := client.SystemStatus(context.Background())
	if err != nil {
		t.Fatalf("SystemStatus: %v", err)
	}
	if !hub.statusCalled {
		t.Fatal("GetStatus route was not called")
	}
	if got := hub.authorizations[0]; got != "Bearer hub-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := hub.contentTypes[0]; got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := hub.protocols[0]; got != "1" {
		t.Fatalf("Connect-Protocol-Version = %q", got)
	}
	if len(hub.statusRequest) != 0 {
		t.Fatalf("GetStatus request body = %v, want {}", hub.statusRequest)
	}
	if status.Version != "v1.2.3" || status.LLMProvider != "openai" || status.LLMModel != "served" {
		t.Fatalf("status = %+v", status)
	}
	if status.ConfigLoaded == nil || !*status.ConfigLoaded || status.LLMAvailable == nil || !*status.LLMAvailable {
		t.Fatalf("status booleans = %+v", status)
	}
	if status.Agents == nil || *status.Agents != 2 {
		t.Fatalf("agents = %v", status.Agents)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "host.yaml") || strings.Contains(string(encoded), "secret") {
		t.Fatalf("configuration path leaked through HubStatus: %s", encoded)
	}
}

// proto JSON omits unpopulated fields, so an absent boolean means "the Hub did
// not report it" and must stay unknown; decoding into a plain bool would
// silently claim false.
func TestSystemStatusKeepsUnreportedFieldsUnknown(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"status":{"version":"v9"}}`
	_, client := fakeDiagnosticHub(t, hub)

	status, err := client.SystemStatus(context.Background())
	if err != nil {
		t.Fatalf("SystemStatus: %v", err)
	}
	if status.ConfigLoaded != nil || status.LLMAvailable != nil || status.LLMAPIKeyConfigured != nil || status.Agents != nil {
		t.Fatalf("unreported fields were invented: %+v", status)
	}
}

// The version is the whole point of this read: an answered document without a
// version is reported as unknown instead of being rendered as a version.
func TestSystemStatusEmptyVersionStaysUnknown(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"status":{"configLoaded":true}}`
	_, client := fakeDiagnosticHub(t, hub)

	status, err := client.SystemStatus(context.Background())
	if err == nil || DiagnosticKind(err) != DiagnosticEmptyVersion {
		t.Fatalf("want %s, got %v", DiagnosticEmptyVersion, err)
	}
	if status.Version != "" {
		t.Fatalf("empty version was filled in: %q", status.Version)
	}
	// The rest of the document is still usable: only the version is unknown.
	if status.ConfigLoaded == nil || !*status.ConfigLoaded {
		t.Fatalf("parsed fields lost on empty version: %+v", status)
	}
}

// A document without "status" means the upstream shape changed (or this is not
// the SystemService at all). It must be a decode failure, never an empty but
// successful self-report.
func TestSystemStatusMissingStatusObjectIsDecodeFailure(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"somethingElse":{}}`
	_, client := fakeDiagnosticHub(t, hub)

	if _, err := client.SystemStatus(context.Background()); err == nil || DiagnosticKind(err) != DiagnosticDecode {
		t.Fatalf("want %s, got %v", DiagnosticDecode, err)
	}
}

func TestDiagnosticReadsClassifyMissingEndpoint(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusStatus = http.StatusNotFound
	hub.statusBody = `{"code":"not_found","message":"no route"}`
	hub.manifestStatus = http.StatusNotFound
	hub.manifestBody = "404 page not found"
	_, client := fakeDiagnosticHub(t, hub)

	if _, err := client.SystemStatus(context.Background()); DiagnosticKind(err) != DiagnosticMissing {
		t.Fatalf("GetStatus: want %s, got %v", DiagnosticMissing, err)
	}
	if _, err := client.ProductManifest(context.Background()); DiagnosticKind(err) != DiagnosticMissing {
		t.Fatalf("manifest: want %s, got %v", DiagnosticMissing, err)
	}
}

func TestDiagnosticReadsClassifyUnauthorized(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusStatus = http.StatusUnauthorized
	hub.statusBody = `{"code":"unauthenticated","message":"invalid access key"}`
	hub.manifestStatus = http.StatusUnauthorized
	hub.manifestBody = `{"error":"invalid or missing access key"}`
	_, client := fakeDiagnosticHub(t, hub)

	_, statusErr := client.SystemStatus(context.Background())
	if DiagnosticKind(statusErr) != DiagnosticUnauthorized {
		t.Fatalf("GetStatus: want %s, got %v", DiagnosticUnauthorized, statusErr)
	}
	_, manifestErr := client.ProductManifest(context.Background())
	if DiagnosticKind(manifestErr) != DiagnosticUnauthorized {
		t.Fatalf("manifest: want %s, got %v", DiagnosticUnauthorized, manifestErr)
	}
	// The bearer token itself must not be echoed by the classified error.
	if strings.Contains(statusErr.Error()+manifestErr.Error(), "hub-token") {
		t.Fatal("the access token leaked into a diagnostic error")
	}
}

func TestDiagnosticReadsClassifyUnreachable(t *testing.T) {
	srv, client := fakeDiagnosticHub(t, newDiagnosticHub())
	srv.Close() // the endpoint is now refused, the process would be stopped

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.SystemStatus(ctx); DiagnosticKind(err) != DiagnosticUnreachable {
		t.Fatalf("GetStatus: want %s, got %v", DiagnosticUnreachable, err)
	}
	if _, err := client.ProductManifest(ctx); DiagnosticKind(err) != DiagnosticUnreachable {
		t.Fatalf("manifest: want %s, got %v", DiagnosticUnreachable, err)
	}
}

func TestDiagnosticReadsClassifyMalformedJSON(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"status":`
	hub.manifestBody = `<html>not json</html>`
	_, client := fakeDiagnosticHub(t, hub)

	if _, err := client.SystemStatus(context.Background()); DiagnosticKind(err) != DiagnosticDecode {
		t.Fatalf("GetStatus: want %s, got %v", DiagnosticDecode, err)
	}
	if _, err := client.ProductManifest(context.Background()); DiagnosticKind(err) != DiagnosticDecode {
		t.Fatalf("manifest: want %s, got %v", DiagnosticDecode, err)
	}
}

func TestProductManifestReadsDeclaredSurfaceOnly(t *testing.T) {
	hub := newDiagnosticHub()
	// apiRoutes / aopTypes / uiContributions / unknown fields are dropped: the
	// console only needs the declaration's identity and version.
	hub.manifestBody = `{"product":"cyber-harness","version":"v1.2.3","capabilities":[{"id":"core","title":"Cyber Harness","version":"1","apiRoutes":["/api/x"],"aopTypes":["a"],"uiContributions":["b"],"unknown":1}],"profiles":[{"id":"cyber-scan","title":"Scan"}],"unknownTop":true}`
	_, client := fakeDiagnosticHub(t, hub)

	manifest, err := client.ProductManifest(context.Background())
	if err != nil {
		t.Fatalf("ProductManifest: %v", err)
	}
	if !hub.manifestCalled {
		t.Fatal("/api/manifest route was not called")
	}
	if got := hub.authorizations[0]; got != "Bearer hub-token" {
		t.Fatalf("Authorization = %q", got)
	}
	if manifest.Product != "cyber-harness" || manifest.Version != "v1.2.3" {
		t.Fatalf("manifest = %+v", manifest)
	}
	if len(manifest.Capabilities) != 1 || manifest.Capabilities[0].ID != "core" || manifest.Capabilities[0].Version != "1" {
		t.Fatalf("capabilities = %+v", manifest.Capabilities)
	}
	if len(manifest.Profiles) != 1 || manifest.Profiles[0].ID != "cyber-scan" {
		t.Fatalf("profiles = %+v", manifest.Profiles)
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, dropped := range []string{"apiRoutes", "aopTypes", "uiContributions", "unknown"} {
		if strings.Contains(string(encoded), dropped) {
			t.Fatalf("unknown field %q survived into ProductManifest: %s", dropped, encoded)
		}
	}
}

// A scan-style endpoint has no /api/manifest (docs/06 §4: zero route hits in
// the scan binary). Reading it must report a missing interface, never an empty
// declaration that the console could mistake for "the product declares nothing".
func TestProductManifestMissingOnScanStyleEndpoint(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"status":{"version":"v1.2.3"}}`
	hub.manifestStatus = http.StatusNotFound
	hub.manifestBody = "404 page not found"
	_, client := fakeDiagnosticHub(t, hub)

	if _, err := client.SystemStatus(context.Background()); err != nil {
		t.Fatalf("the Hub-side status read should still work: %v", err)
	}
	manifest, err := client.ProductManifest(context.Background())
	if DiagnosticKind(err) != DiagnosticMissing {
		t.Fatalf("want %s, got %v", DiagnosticMissing, err)
	}
	if manifest.Product != "" || len(manifest.Capabilities) != 0 {
		t.Fatalf("a missing manifest was invented: %+v", manifest)
	}
}

func TestProductManifestEmptyVersionStaysUnknown(t *testing.T) {
	hub := newDiagnosticHub()
	hub.manifestBody = `{"product":"cyber-harness","capabilities":[{"id":"core"}]}`
	_, client := fakeDiagnosticHub(t, hub)

	manifest, err := client.ProductManifest(context.Background())
	if DiagnosticKind(err) != DiagnosticEmptyVersion {
		t.Fatalf("want %s, got %v", DiagnosticEmptyVersion, err)
	}
	if manifest.Product != "cyber-harness" || len(manifest.Capabilities) != 1 {
		t.Fatalf("declared surface lost on empty version: %+v", manifest)
	}
}

// The read budget is the caller's context: the timeout must end as a timeout
// classification, not as "unreachable" or a partial success.
func TestDiagnosticReadTimeoutIsClassified(t *testing.T) {
	hub := newDiagnosticHub()
	hub.statusBody = `{"status":{"version":"slow"}}`
	hub.statusDelay = 300 * time.Millisecond
	_, client := fakeDiagnosticHub(t, hub)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.SystemStatus(ctx); DiagnosticKind(err) != DiagnosticTimeout {
		t.Fatalf("want %s, got %v", DiagnosticTimeout, err)
	}
}
