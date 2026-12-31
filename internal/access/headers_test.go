package access

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHeadersMaterialPreservesOrderDuplicatesAndContentVersion(t *testing.T) {
	root := t.TempDir()
	raw := `{"schema_version":1,"headers":[{"name":"X-CSRF-Token","value":"csrf-secret-value"},{"name":"Authorization","value":"Bearer bearer-secret-value"},{"name":"X-Trace","value":"first-trace-value"},{"name":"X-Trace","value":"second-trace-value"},{"name":"Cookie","value":"sid=cookie-sid-value; csrf=cookie-csrf-value"}]}`
	entry, err := Create(root, Input{
		Name: "订单后台 A", Kind: HeadersKind, Origin: "https://App.Example.test:443/",
		PathPrefixes: []string{"/api/"}, Sharing: &SharingPolicy{Mode: SharingProject},
		Material: json.RawMessage(raw),
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Origin != "https://app.example.test" || entry.URL != entry.Origin {
		t.Fatalf("origin was not canonicalized: %+v", entry)
	}
	if !slices.Equal(entry.PathPrefixes, []string{"/api"}) || entry.HeaderCount != 5 || entry.Sharing == nil || entry.Sharing.Mode != SharingProject {
		t.Fatalf("scope metadata = %+v", entry)
	}
	if len(entry.MaterialSHA256) != 64 || strings.Contains(entry.MaterialSHA256, "secret") {
		t.Fatalf("material version = %q", entry.MaterialSHA256)
	}
	material, err := Material(root, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := MaterialSHA256(material); got != entry.MaterialSHA256 {
		t.Fatalf("content version %q does not hash stored bytes (%q)", entry.MaterialSHA256, got)
	}
	parsed, err := ParseHeaderMaterial(material)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Headers) != 5 || parsed.Headers[0].Name != "X-CSRF-Token" || parsed.Headers[2].Name != "X-Trace" ||
		parsed.Headers[2].Value != "first-trace-value" || parsed.Headers[3].Value != "second-trace-value" {
		t.Fatalf("header order or duplicate values changed: %+v", parsed.Headers)
	}
	meta, err := os.ReadFile(filepath.Join(root, ".access", entry.ID, "entry.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"csrf-secret-value", "bearer-secret-value", "cookie-sid-value", "first-trace-value", "Authorization", "X-CSRF-Token"} {
		if strings.Contains(string(meta), secret) {
			t.Fatalf("metadata leaked %q: %s", secret, meta)
		}
	}

	for _, target := range []string{
		"https://APP.example.test:443/api",
		"https://app.example.test/api/orders?ignored=1",
		"https://app.example.test:443/api/orders/../x",
	} {
		origin, path, err := CheckTarget(entry, target)
		if err != nil || origin != entry.Origin || !strings.HasPrefix(path, "/api") {
			t.Fatalf("target %q: origin=%q path=%q err=%v", target, origin, path, err)
		}
	}
	for _, target := range []string{
		"https://app.example.test/apix",
		"https://app.example.test/api2/orders",
		"https://app.example.test/api/../admin",
		"https://app.example.test/api/%2e%2e/admin",
		"https://app.example.test:8443/api/orders",
		"http://app.example.test/api/orders",
		"https://user:pass@app.example.test/api/orders",
	} {
		if origin, path, err := CheckTarget(entry, target); err == nil {
			t.Fatalf("target %q escaped credential scope: origin=%q path=%q", target, origin, path)
		}
	}
}

func TestHeadersOriginRejectsPathQueryAndFragment(t *testing.T) {
	for _, origin := range []string{
		"https://example.test/login",
		"https://example.test/?from=test",
		"https://example.test/#section",
		"https://user:pass@example.test",
	} {
		if _, err := Create(t.TempDir(), Input{
			Kind: HeadersKind, Origin: origin, Sharing: &SharingPolicy{Mode: SharingProject},
			Material: json.RawMessage(`{"schema_version":1,"headers":[{"name":"X-Test","value":"test-value"}]}`),
		}); err == nil {
			t.Fatalf("headers origin accepted %q", origin)
		}
	}
}

func TestHeadersWithoutPathPrefixesOnlyBindsExactOrigin(t *testing.T) {
	root := t.TempDir()
	entry, err := Create(root, Input{
		Kind: HeadersKind, Origin: "http://example.test:80", Sharing: &SharingPolicy{Mode: SharingProject},
		Material: json.RawMessage(`{"schema_version":1,"headers":[{"name":"X-Api-Key","value":"api-key-value"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Origin != "http://example.test" || len(entry.PathPrefixes) != 0 {
		t.Fatalf("entry scope = %+v", entry)
	}
	if _, _, err := CheckTarget(entry, "http://example.test/anything"); err != nil {
		t.Fatalf("whole-origin scope rejected a same-origin path: %v", err)
	}
	if _, _, err := CheckTarget(entry, "http://example.test:8080/anything"); err == nil {
		t.Fatal("different port was accepted")
	}
	if _, _, err := CheckTarget(entry, "http://sub.example.test/anything"); err == nil {
		t.Fatal("different host was accepted")
	}
}

func TestCreateHeadersRejectsUnsafeOrAmbiguousInput(t *testing.T) {
	valid := `{"schema_version":1,"headers":[{"name":"X-Test","value":"test-value"}]}`
	tests := []struct {
		name   string
		raw    string
		prefix []string
		share  *SharingPolicy
	}{
		{name: "missing schema version", raw: `{"headers":[{"name":"X-Test","value":"test-value"}]}`},
		{name: "unknown schema version", raw: `{"schema_version":2,"headers":[{"name":"X-Test","value":"test-value"}]}`},
		{name: "unknown field", raw: `{"schema_version":1,"headers":[{"name":"X-Test","value":"test-value"}],"extra":true}`},
		{name: "no headers", raw: `{"schema_version":1,"headers":[]}`},
		{name: "host header", raw: `{"schema_version":1,"headers":[{"name":"Host","value":"other.test"}]}`},
		{name: "content length header", raw: `{"schema_version":1,"headers":[{"name":"content-length","value":"10"}]}`},
		{name: "transfer encoding header", raw: `{"schema_version":1,"headers":[{"name":"Transfer-Encoding","value":"chunked"}]}`},
		{name: "connection header", raw: `{"schema_version":1,"headers":[{"name":"Connection","value":"keep-alive"}]}`},
		{name: "header name with space", raw: `{"schema_version":1,"headers":[{"name":"X Bad","value":"test-value"}]}`},
		{name: "crlf value", raw: `{"schema_version":1,"headers":[{"name":"X-Test","value":"one\r\ntwo"}]}`},
		{name: "nul value", raw: `{"schema_version":1,"headers":[{"name":"X-Test","value":"one\u0000two"}]}`},
		{name: "missing sharing", raw: valid, share: nil},
		{name: "unknown sharing mode", raw: valid, share: &SharingPolicy{Mode: "world"}},
		{name: "intents mode empty", raw: valid, share: &SharingPolicy{Mode: SharingIntents}},
		{name: "project mode with intents", raw: valid, share: &SharingPolicy{Mode: SharingProject, Intents: []string{"in_1"}}},
		{name: "relative path prefix", raw: valid, prefix: []string{"api/"}},
		{name: "path prefix with query", raw: valid, prefix: []string{"/api?x=1"}},
		{name: "path prefix with backslash", raw: valid, prefix: []string{`/api\admin`}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			share := test.share
			if test.name != "missing sharing" && share == nil {
				share = &SharingPolicy{Mode: SharingProject}
			}
			if _, err := Create(root, Input{
				Kind: HeadersKind, Origin: "https://example.test", PathPrefixes: test.prefix,
				Sharing: share, Material: json.RawMessage(test.raw),
			}); err == nil {
				t.Fatal("unsafe material was accepted")
			}
			rows, err := List(root)
			if err != nil || len(rows) != 0 {
				t.Fatalf("rejected material left entries: %+v %v", rows, err)
			}
		})
	}
}

func TestSharingAllowsOnlyProjectOrListedIntents(t *testing.T) {
	if !SharingAllows(&SharingPolicy{Mode: SharingProject}, "in_any") {
		t.Fatal("project policy did not allow a project intent")
	}
	if !SharingAllows(&SharingPolicy{Mode: SharingIntents, Intents: []string{"in_a"}}, "in_a") {
		t.Fatal("listed intent was denied")
	}
	if SharingAllows(&SharingPolicy{Mode: SharingIntents, Intents: []string{"in_a"}}, "in_b") {
		t.Fatal("unlisted intent was allowed")
	}
	if SharingAllows(&SharingPolicy{Mode: SharingOperator}, "in_a") {
		t.Fatal("operator-only credential allowed an executor")
	}
	if SharingAllows(nil, "in_a") {
		t.Fatal("missing policy allowed an executor")
	}
}

func TestSecretValuesCoversStructuredAndLegacyCustomHeaders(t *testing.T) {
	root := t.TempDir()
	if _, err := Create(root, Input{
		Kind: HeadersKind, Origin: "https://example.test", Sharing: &SharingPolicy{Mode: SharingProject},
		Material: json.RawMessage(`{"schema_version":1,"headers":[{"name":"X-CSRF-Token","value":"custom-csrf-value"},{"name":"Authorization","value":"Bearer bearer-secret-token"},{"name":"X-Custom-Auth","value":"Token custom-auth-token"},{"name":"Cookie","value":"sid=cookie-sid-value; csrf=cookie-csrf-value"},{"name":"X-Key","value":"custom-key-secret-value"},{"name":"X-ApiKey","value":"custom-apikey-secret-value"},{"name":"Content-Type","value":"application/json"},{"name":"Accept","value":"application/json"},{"name":"User-Agent","value":"Mozilla/5.0 benign-agent-value"},{"name":"X-Request-Id","value":"benign-request-id-value"}]}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(root, Input{
		Kind: "request", Origin: "https://legacy.test",
		Material: json.RawMessage(`{"method":"GET","url":"https://legacy.test/me","headers":{"X-Auth-Token":"legacy-custom-token","Authorization":"Bearer legacy-bearer-token","Cookie":"legacy-sid=legacy-cookie-value","Content-Type":"application/json","Accept":"application/json"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	values := SecretValues(root)
	for _, want := range []string{
		"custom-csrf-value", "bearer-secret-token", "custom-auth-token", "custom-auth-token", "cookie-sid-value", "cookie-csrf-value",
		"custom-key-secret-value", "custom-apikey-secret-value",
		"legacy-custom-token", "legacy-bearer-token", "legacy-cookie-value",
	} {
		if !slices.Contains(values, want) {
			t.Fatalf("secret %q missing from %v", want, values)
		}
	}
	for _, benign := range []string{"application/json", "Mozilla/5.0 benign-agent-value", "benign-request-id-value"} {
		if slices.Contains(values, benign) {
			t.Fatalf("benign header value %q was misclassified as a secret", benign)
		}
	}
}

func TestSecretValuesLeavesOrdinaryRequestTransportHeadersAlone(t *testing.T) {
	root := t.TempDir()
	if _, err := Create(root, Input{
		Kind: "request", Origin: "https://legacy.test",
		Material: json.RawMessage(`{"method":"GET","url":"https://legacy.test/me","headers":{"Host":"app.example.test","X-Forwarded-For":"10.0.0.5","X-Forwarded-Proto":"https","X-Real-IP":"10.0.0.6","Content-Length":"1024","Connection":"keep-alive","Date":"Wed, 31 Dec 2026 00:00:00 GMT","Server":"nginx/1.25.3","ETag":"abcdef123456","Forwarded":"for=10.0.0.5;proto=https","Authorization":"Bearer custom-bearer-secret-value"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	values := SecretValues(root)
	for _, benign := range []string{
		"app.example.test", "10.0.0.5", "https", "10.0.0.6", "1024", "keep-alive",
		"Wed, 31 Dec 2026 00:00:00 GMT", "nginx/1.25.3", "abcdef123456", "for=10.0.0.5;proto=https",
	} {
		if slices.Contains(values, benign) {
			t.Fatalf("ordinary transport header value %q was classified as a secret: %v", benign, values)
		}
	}
	if !slices.Contains(values, "custom-bearer-secret-value") {
		t.Fatalf("authorization secret missing from %v", values)
	}
}
