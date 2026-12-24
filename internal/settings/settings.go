package settings

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/kksty/saker/internal/modelclient"
)

const MaxAuxiliaryConcurrency = 8

type Model struct {
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key"`
	Model         string `json:"model"`
	Provider      string `json:"provider,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
}

type Runtime struct {
	AuxiliaryConcurrency int `json:"auxiliary_concurrency,omitempty"`
}

func (r Runtime) Validate() error {
	if r.AuxiliaryConcurrency < 1 || r.AuxiliaryConcurrency > MaxAuxiliaryConcurrency {
		return fmt.Errorf("auxiliary_concurrency 必须在 1..%d 之间", MaxAuxiliaryConcurrency)
	}
	return nil
}

type File struct {
	Model   Model   `json:"model"`
	Runtime Runtime `json:"runtime,omitempty"`
}

type Store struct {
	mu      sync.RWMutex
	path    string
	writeMu sync.Mutex
	harness string
	f       File

	profile string
	lastErr error
}

func Load(path string) (*Store, error) {
	return LoadAt(path, HarnessConfigPath())
}

func LoadAt(path, harness string) (*Store, error) {
	s := &Store{path: path, harness: harness}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.f); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	case os.IsNotExist(err):
	default:
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string {
	if s.harness != "" {
		return s.harness
	}
	return s.path
}

func (s *Store) LegacyPath() string { return s.path }

func (s *Store) Get() File {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.f
}

func (s *Store) RuntimeSettings() Runtime {
	s.mu.RLock()
	rt := s.f.Runtime
	s.mu.RUnlock()
	if rt.AuxiliaryConcurrency <= 0 {
		rt.AuxiliaryConcurrency = 1
	}
	if rt.AuxiliaryConcurrency > MaxAuxiliaryConcurrency {
		rt.AuxiliaryConcurrency = MaxAuxiliaryConcurrency
	}
	return rt
}

func (s *Store) SetRuntime(rt Runtime) error {
	if err := rt.Validate(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.Runtime = rt
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.mu.Unlock()
	return nil
}

func (s *Store) harnessModel() Model {
	if s.harness == "" {
		return s.Get().Model
	}
	m, profile, err := readHarnessModel(s.harness)
	s.mu.Lock()
	s.lastErr = err
	if err == nil {
		s.profile = profile
	}
	legacy := s.f.Model
	s.mu.Unlock()
	if err != nil {
		return legacy
	}
	if !m.any() {
		return legacy
	}
	return m
}

func (s *Store) SavedModelIdentity() (provider, name string, ok bool) {
	m, _, err := readHarnessModel(s.harness)
	if err != nil {
		return "", "", false
	}
	if !m.any() {
		m = s.Get().Model
	}
	return m.Provider, m.Model, true
}

func (s *Store) Effective() Model {
	return withEnv(s.harnessModel())
}

func withEnv(m Model) Model {
	if m.BaseURL == "" {
		m.BaseURL = strings.TrimSpace(os.Getenv("CYBER_BASE_URL"))
	}
	if m.APIKey == "" {
		m.APIKey = strings.TrimSpace(os.Getenv("CYBER_API_KEY"))
	}
	if m.Model == "" {
		m.Model = strings.TrimSpace(os.Getenv("CYBER_MODEL"))
	}
	if m.Provider == "" {
		m.Provider = strings.TrimSpace(os.Getenv("CYBER_PROVIDER"))
	}
	if m.ContextWindow <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CYBER_CONTEXT_WINDOW"))); err == nil {
			m.ContextWindow = n
		}
	}
	if m.MaxTokens <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CYBER_MAX_TOKENS"))); err == nil {
			m.MaxTokens = n
		}
	}
	m.BaseURL = modelclient.NormalizeOpenCodeBase(m.BaseURL)
	return m
}

func (m Model) any() bool {
	return m.BaseURL != "" || m.APIKey != "" || m.Model != "" || m.Provider != "" ||
		m.ContextWindow > 0 || m.MaxTokens > 0
}

func (s *Store) Save(f File) error {
	f.Model.BaseURL = modelclient.NormalizeOpenCodeBase(f.Model.BaseURL)
	if err := f.Model.Validate(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if f.Runtime.AuxiliaryConcurrency == 0 {
		s.mu.RLock()
		f.Runtime = s.f.Runtime
		s.mu.RUnlock()
	}
	if s.harness != "" {
		if err := writeHarnessModel(s.harness, f.Model); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.lastErr = nil
	s.mu.Unlock()
	return nil
}

func (s *Store) Profile() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.profile
}

func (s *Store) HarnessError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastErr
}

func (m Model) Configured() bool {
	return strings.TrimSpace(m.BaseURL) != "" &&
		strings.TrimSpace(m.APIKey) != "" &&
		strings.TrimSpace(m.Model) != ""
}

func (m Model) Validate() error {
	if m.BaseURL != "" {
		u, err := url.Parse(m.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("base_url 不是合法地址：%q", m.BaseURL)
		}
	}
	if m.ContextWindow < 0 || m.MaxTokens < 0 {
		return fmt.Errorf("context_window / max_tokens 不能为负")
	}
	return nil
}

func (m Model) Env() []string {
	var out []string
	add := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, k+"="+v)
		}
	}
	add("CYBER_BASE_URL", m.BaseURL)
	add("CYBER_API_KEY", m.APIKey)
	add("CYBER_MODEL", m.Model)
	add("CYBER_PROVIDER", m.Provider)
	return out
}

func (m Model) AuditArgs() []string {
	var out []string
	if m.ContextWindow > 0 {
		out = append(out, "--context-window", strconv.Itoa(m.ContextWindow))
	}
	if m.MaxTokens > 0 {
		out = append(out, "--max-tokens", strconv.Itoa(m.MaxTokens))
	}
	return out
}

type View struct {
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key,omitempty"`
	APIKeySet     bool   `json:"api_key_set"`
	Model         string `json:"model"`
	Provider      string `json:"provider,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	Configured    bool   `json:"configured"`
	Path          string `json:"path"`
	LegacyPath    string `json:"legacy_path,omitempty"`
	Profile       string `json:"active_profile,omitempty"`
	HarnessError  string `json:"harness_error,omitempty"`

	McpServers     map[string]MCPServer `json:"mcp_servers,omitempty"`
	SearchHasKey   bool                 `json:"search_has_key"`
	SearchKeyCount int                  `json:"search_key_count,omitempty"`
	ProductError   string               `json:"product_error,omitempty"`

	Guardrail         GuardrailPolicyView `json:"guardrail"`
	GuardrailEditable bool                `json:"guardrail_editable"`
	Gateway           GatewayView         `json:"gateway"`

	TrafficBodyRetentionBytes          *int64 `json:"traffic_body_retention_bytes,omitempty"`
	TrafficBodyRetentionEffectiveBytes int64  `json:"traffic_body_retention_effective_bytes"`
	TrafficBodyRetentionDefault        int64  `json:"traffic_body_retention_default"`
	TrafficBodyRetentionMin            int64  `json:"traffic_body_retention_min_bytes"`
	TrafficBodyRetentionMax            int64  `json:"traffic_body_retention_max_bytes"`
	TrafficBodyRetentionExplicit       bool   `json:"traffic_body_retention_explicit"`
	TrafficBodyRetentionSource         string `json:"traffic_body_retention_source,omitempty"`

	SearchTavilyKey string `json:"search_tavily_key,omitempty"`
	ClearSearchKey  bool   `json:"clear_search_key,omitempty"`

	Applied         string `json:"applied,omitempty"`
	RequiresRestart bool   `json:"requires_restart,omitempty"`
	RestartReason   string `json:"restart_reason,omitempty"`
}

func ViewOf(m Model, path string) View {
	return View{
		BaseURL:       m.BaseURL,
		APIKeySet:     strings.TrimSpace(m.APIKey) != "",
		Model:         m.Model,
		Provider:      m.Provider,
		ContextWindow: m.ContextWindow,
		MaxTokens:     m.MaxTokens,
		Configured:    m.Configured(),
		Path:          path,
	}
}

func (s *Store) View() View {
	v := ViewOf(s.Effective(), s.Path())
	v.LegacyPath = s.LegacyPath()
	v.Profile = s.Profile()
	if err := s.HarnessError(); err != nil {
		v.HarnessError = err.Error()
	}
	if product, err := s.ProductView(); err != nil {
		v.ProductError = err.Error()
	} else {
		v.McpServers = product.MCPServers
		v.SearchHasKey = product.SearchKeySet
		v.SearchKeyCount = product.SearchKeyCount
	}
	v.Guardrail = s.GuardrailPolicy()
	v.GuardrailEditable = s.harness != "" && v.HarnessError == ""
	v.Gateway = s.gatewayView()
	retention := s.TrafficRetention()
	explicitBytes := int64(0)
	if retention.Explicit {
		explicitBytes = retention.Bytes
	}
	v.TrafficBodyRetentionBytes = &explicitBytes
	v.TrafficBodyRetentionEffectiveBytes = retention.Bytes
	v.TrafficBodyRetentionDefault = retention.Default
	v.TrafficBodyRetentionMin = retention.Min
	v.TrafficBodyRetentionMax = retention.Max
	v.TrafficBodyRetentionExplicit = retention.Explicit
	v.TrafficBodyRetentionSource = retention.Source
	return v
}

func ApplyView(cur Model, in View) Model {
	out := Model{
		BaseURL:       strings.TrimSpace(in.BaseURL),
		Model:         strings.TrimSpace(in.Model),
		Provider:      strings.TrimSpace(in.Provider),
		ContextWindow: in.ContextWindow,
		MaxTokens:     in.MaxTokens,
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		out.APIKey = k
	} else {
		out.APIKey = cur.APIKey
	}
	return out
}
