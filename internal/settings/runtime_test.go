package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/kksty/saker/internal/ws"
)

func TestRuntimeConfigUsesOnlySingleConnectionAndPreservesSourceFile(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "cyber.yaml")
	document := `llm:
  active_profile: chosen
  providers:
    - id: chosen
      provider: openai
      base_url: http://gateway.test/v1
      model: gateway-route
      api_key: gateway-key
      api_keys: [retired-spare]
      tier: strong
      fallback: retired
    - id: retired
      base_url: http://retired.test/v1
      model: retired-model
      api_key: retired-key
agent:
  timeout: 60
`
	if err := os.WriteFile(source, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"providers:", "active_profile:", "api_keys:", "tier:", "fallback:", "retired"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("runtime kept %s: %s", forbidden, data)
		}
	}
	for _, want := range []string{"gateway-route", "gateway-key", "http://gateway.test/v1", "timeout: 60"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %s", want)
		}
	}
	original, _ := os.ReadFile(source)
	if string(original) != document {
		t.Fatal("reading runtime mutated operator configuration")
	}
	same, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil || same != path {
		t.Fatal("unchanged runtime configuration changed path")
	}
	for _, secret := range []string{"gateway-key", "retired-key", "retired-spare"} {
		found := false
		for _, v := range s.SecretValues() {
			if v == secret {
				found = true
			}
		}
		if !found {
			t.Fatalf("historic secret not redacted: %s", secret)
		}
	}
}
func TestSingleConnectionDoesNotSelectSpareKeys(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "cyber.yaml")
	if err := os.WriteFile(source, []byte("llm:\n  active_profile: old\n  providers:\n    - id: old\n      base_url: http://gateway.test/v1\n      model: route\n      api_keys: [spare-one, spare-two]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if s.Effective().APIKey != "" {
		t.Fatal("removed key pool still supplies a credential")
	}
}

func runtimeDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("runtime config 不是合法 YAML：%v\n%s", err, data)
	}
	return doc
}

func runtimeSection(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	raw, ok := doc[key]
	if !ok {
		t.Fatalf("runtime config 缺少 %s 段：%v", key, doc)
	}
	section, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("runtime config 的 %s 段不是映射：%T", key, raw)
	}
	return section
}

func runtimeInt(t *testing.T, section map[string]any, key string) int64 {
	t.Helper()
	switch v := section[key].(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case uint64:
		return int64(v)
	default:
		t.Fatalf("%s 不是整数：%T (%v)", key, section[key], section[key])
		return 0
	}
}

func writeOperatorConfig(t *testing.T, dir, document string) string {
	t.Helper()
	source := filepath.Join(dir, "cyber.yaml")
	if err := os.WriteFile(source, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	return source
}

func generateRuntime(t *testing.T, source string) string {
	t.Helper()
	s, err := LoadAt(filepath.Join(filepath.Dir(source), "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.RuntimeConfig(filepath.Join(filepath.Dir(source), "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRuntimeConfigWritesBoundedTrafficDefaults(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, `llm:
  active_profile: chosen
  providers:
    - id: chosen
      provider: openai
      base_url: http://gateway.test/v1
      model: gateway-route
      api_key: gateway-key
`)
	doc := runtimeDocument(t, generateRuntime(t, source))
	traffic := runtimeSection(t, doc, "traffic")
	if got := traffic["body_storage"]; got != "disk" {
		t.Fatalf("body_storage = %v, want disk", got)
	}
	if got := runtimeInt(t, traffic, "body_max_bytes"); got != 8388608 {
		t.Fatalf("body_max_bytes = %d, want 8388608", got)
	}
	if got := runtimeInt(t, traffic, "body_retention_bytes"); got != 2147483648 {
		t.Fatalf("body_retention_bytes = %d, want 2147483648", got)
	}
}

func TestTrafficBodyCapFitsTheAOPFrame(t *testing.T) {
	if got := 2*defaultTrafficBodyMaxBytes + trafficEventEnvelopeReserve; got > ws.MaxMessage {
		t.Fatalf("two default bodies + envelope = %d bytes, over the %d-byte AOP frame cap", got, ws.MaxMessage)
	}
	if got := maxTrafficBodyBytes(); got < defaultTrafficBodyMaxBytes {
		t.Fatalf("per-body max %d is below the default %d", got, defaultTrafficBodyMaxBytes)
	}
}

func TestRuntimeConfigRejectsBodyTooLargeForAOPFrame(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, fmt.Sprintf("llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ntraffic:\n  body_max_bytes: %d\n", maxTrafficBodyBytes()+1))
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RuntimeConfig(filepath.Join(dir, "runtime")); err == nil || !strings.Contains(err.Error(), "AOP 单帧") {
		t.Fatalf("body over the AOP frame cap was accepted: %v", err)
	}
}

func TestRuntimeConfigFillsOnlyMissingTrafficKeys(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, `llm:
  base_url: http://gateway.test/v1
  model: route
  api_key: key
traffic:
  body_max_bytes: 4096
`)
	doc := runtimeDocument(t, generateRuntime(t, source))
	traffic := runtimeSection(t, doc, "traffic")
	if got := runtimeInt(t, traffic, "body_max_bytes"); got != 4096 {
		t.Fatalf("explicit body_max_bytes overwritten: %d", got)
	}
	if got := traffic["body_storage"]; got != "disk" {
		t.Fatalf("missing body_storage not defaulted: %v", got)
	}
	if got := runtimeInt(t, traffic, "body_retention_bytes"); got != 2147483648 {
		t.Fatalf("missing body_retention_bytes not defaulted: %d", got)
	}
}

func TestRuntimeConfigPreservesProductSectionsAndExplicitTraffic(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, `llm:
  active_profile: chosen
  providers:
    - id: chosen
      base_url: http://gateway.test/v1
      model: gateway-route
      api_key: gateway-key
      tier: strong
agent:
  timeout: 60
  tools: [bash, browser]
traffic:
  body_storage: none
  body_max_bytes: 1048576
  body_retention_bytes: 4194304
mcp:
  mcpServers:
    browser:
      command: npx
      args: [browser-mcp]
search:
  tavily_keys: search-key
guardrail:
  provider: jev
  mode: auto
jev:
  api_key: ""
`)
	path := generateRuntime(t, source)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := runtimeDocument(t, path)

	traffic := runtimeSection(t, doc, "traffic")
	if got := traffic["body_storage"]; got != "none" {
		t.Fatalf("operator's explicit body_storage overwritten: %v", got)
	}
	if got := runtimeInt(t, traffic, "body_max_bytes"); got != 1048576 {
		t.Fatalf("operator's explicit body_max_bytes overwritten: %d", got)
	}
	if got := runtimeInt(t, traffic, "body_retention_bytes"); got != 4194304 {
		t.Fatalf("operator's explicit body_retention_bytes overwritten: %d", got)
	}

	if _, ok := doc["extensions"]; ok {
		t.Fatalf("legacy extensions envelope leaked into the runtime document: %s", data)
	}
	for _, section := range []string{"mcp", "search", "guardrail", "jev"} {
		runtimeSection(t, doc, section)
	}
	if !strings.Contains(string(data), "npx") || !strings.Contains(string(data), "search-key") {
		t.Fatalf("product section values were not passed through: %s", data)
	}
	agent := runtimeSection(t, doc, "agent")
	if got := runtimeInt(t, agent, "timeout"); got != 60 {
		t.Fatalf("agent.timeout = %d, want 60", got)
	}

	llm := runtimeSection(t, doc, "llm")
	for _, forbidden := range []string{"providers", "active_profile", "api_keys", "tier", "fallback"} {
		if _, ok := llm[forbidden]; ok {
			t.Fatalf("runtime llm section kept %q: %s", forbidden, data)
		}
	}
	if llm["model"] != "gateway-route" || llm["api_key"] != "gateway-key" {
		t.Fatalf("runtime llm section lost the active connection: %v", llm)
	}
}

func TestInvalidConfigIsRejectedBeforeWritingOrStarting(t *testing.T) {
	for _, body := range []string{"extensions:\n  guardrail:\n    provider: jev\n", "- bad\n", "extensions: null\n"} {
		dir := t.TempDir()
		source := writeOperatorConfig(t, dir, body)
		s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateRuntimeConfig(); err == nil {
			t.Fatal("invalid config accepted for runtime")
		}
		if _, _, err := readHarnessModel(source); err == nil {
			t.Fatal("invalid config accepted for model read")
		}
		if err := writeHarnessModel(source, Model{Model: "new"}); err == nil {
			t.Fatal("model save replaced invalid config")
		}
		if err := s.SetTrafficBodyRetention(0); err == nil {
			t.Fatal("unrelated edit accepted invalid config")
		}
		if data, err := os.ReadFile(source); err != nil || string(data) != body {
			t.Fatalf("config changed on rejection: %q %v", data, err)
		}
	}
}

func TestRuntimeConfigRejectsInvalidTrafficValues(t *testing.T) {
	for name, document := range map[string]string{
		"bad storage":       "traffic:\n  body_storage: memory\n",
		"negative limit":    "traffic:\n  body_max_bytes: -1\n",
		"retention too low": "traffic:\n  body_max_bytes: 8388608\n  body_retention_bytes: 1048576\n",
		"not a mapping":     "traffic: disk\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n"+document)
			s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.RuntimeConfig(filepath.Join(dir, "runtime")); err == nil {
				t.Fatalf("invalid traffic config was written to the runtime document: %s", document)
			}
		})
	}
}

func TestSharedRuntimeConfigDropsScanSections(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, `llm:
  base_url: http://gateway.test/v1
  model: route
  api_key: key
agent:
  timeout: 60
traffic:
  body_storage: disk
mcp:
  mcpServers:
    browser:
      command: npx
search:
  tavily_keys: search-key
guardrail:
  provider: jev
gateway:
  scan:
    base_url: http://127.0.0.1:1
`)
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.SharedRuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	doc := runtimeDocument(t, path)
	for _, kept := range []string{"llm", "agent", "traffic", "gateway"} {
		runtimeSection(t, doc, kept)
	}
	for _, dropped := range []string{"mcp", "search", "guardrail"} {
		if _, ok := doc[dropped]; ok {
			t.Fatalf("hub projection kept the scan-only section %q: %v", dropped, doc)
		}
	}
}

func TestSavedModelIdentityIsDistinctFromEffective(t *testing.T) {
	t.Setenv("CYBER_MODEL", "env-only")
	path := filepath.Join(t.TempDir(), "model.yaml")
	s := &Store{harness: path}
	if _, name, ok := s.SavedModelIdentity(); !ok || name != "" || s.Effective().Model != "env-only" {
		t.Fatal("environment treated as saved")
	}
	if err := os.WriteFile(path, []byte("llm: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.SavedModelIdentity(); ok {
		t.Fatal("invalid configuration reported as readable")
	}
}
