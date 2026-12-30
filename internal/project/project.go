package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const ManifestFile = "project.json"

const (
	PauseKindManualPause      = "manual_pause"
	PauseKindCommanderStandby = "commander_standby"
	PauseKindRestart          = "restart_pause"
	PauseKindNotStarted       = "not_started"
)

type Manifest struct {
	ID                string      `json:"id"`
	Name              string      `json:"name"`
	Kind              string      `json:"kind"`
	Scope             string      `json:"scope,omitempty"`
	Description       string      `json:"description,omitempty"`
	Created           time.Time   `json:"created"`
	ScopeUpdatedAt    time.Time   `json:"scope_updated_at,omitempty"`
	Paused            bool        `json:"paused,omitempty"`
	PauseKind         string      `json:"pause_kind,omitempty"`
	MaxRuns           *int        `json:"max_runs,omitempty"`
	AutoEvidenceLimit *int        `json:"auto_evidence_limit,omitempty"`
	RoundTimeout      string      `json:"round_timeout,omitempty"`
	Nodes             []string    `json:"nodes,omitempty"`
	DefaultNode       string      `json:"default_node,omitempty"`
	NodesConfigured   bool        `json:"nodes_configured,omitempty"`
	PeerPolicy        *PeerPolicy `json:"peer_policy,omitempty"`
}

const KindPentest = "pentest"

func NormalizeKind(raw string) (string, string) {
	kind := strings.ToLower(strings.TrimSpace(raw))
	if kind == "" {
		return KindPentest, ""
	}
	if kind != KindPentest {
		return "", fmt.Sprintf("项目类型无效：当前只支持 %s（收到 %q）", KindPentest, raw)
	}
	return kind, ""
}

const (
	PeerPolicyOpen      = "open"
	PeerPolicyAllowlist = "allowlist"
)

type PeerRule struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type PeerPolicy struct {
	Mode  string     `json:"mode,omitempty"`
	Allow []PeerRule `json:"allow,omitempty"`
}

type Project struct {
	Manifest
	Dir     string
	CaseDir string
	Store   *store.Store

	mu          sync.RWMutex
	writeMu     sync.Mutex
	lifecycleMu sync.Mutex
}

func (p *Project) LockLifecycle() (unlock func()) {
	p.lifecycleMu.Lock()
	return p.lifecycleMu.Unlock
}

func (p *Project) TryLockLifecycle() (unlock func(), ok bool) {
	if !p.lifecycleMu.TryLock() {
		return nil, false
	}
	return p.lifecycleMu.Unlock, true
}

func (p *Project) ScopeText() string {
	return p.TaskText()
}

func (p *Project) TaskText() string {
	if p.Store != nil {
		if doc, ok := p.Store.Document(store.DocumentTask); ok {
			return strings.TrimSpace(doc.Text)
		}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.Scope
}

func (p *Project) IsPaused() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.Paused
}

func (p *Project) SetPaused(paused bool) error {
	return p.SetPausedWithKind(paused, "")
}

func (p *Project) SetPausedWithKind(paused bool, kind string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	p.Paused = paused
	switch {
	case !paused:
		p.PauseKind = ""
	case kind != "":
		p.PauseKind = kind
	}
	return p.writeOrRestore(func() { p.Paused, p.PauseKind = before.Paused, before.PauseKind })
}

func (p *Project) PauseKindOf() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.PauseKind
}

func (p *Project) DescriptionText() string {
	if p.Store != nil {
		if doc, ok := p.Store.Document(store.DocumentConstraints); ok {
			return strings.TrimSpace(doc.Text)
		}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.Description
}

func (p *Project) BriefRevisedAt() time.Time {
	p.mu.RLock()
	revision := p.ScopeUpdatedAt
	if revision.IsZero() {
		revision = p.Created
	}
	p.mu.RUnlock()
	if p.Store != nil {
		for _, doc := range p.Store.Documents() {
			if (doc.Kind == store.DocumentTask || doc.Kind == store.DocumentConstraints) && doc.UpdatedAt.After(revision) {
				revision = doc.UpdatedAt
			}
		}
	}
	return revision
}

func (p *Project) NodeBinding() ([]string, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.Nodes...), p.DefaultNode
}

func (p *Project) MaxRunsOverride() (int, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.MaxRuns == nil {
		return 0, false
	}
	return *p.MaxRuns, true
}

func (m Manifest) AutoEvidenceLimitOverride() (int, bool) {
	if m.AutoEvidenceLimit == nil {
		return 0, false
	}
	return *m.AutoEvidenceLimit, true
}

func (p *Project) AutoEvidenceLimitOverride() (int, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.Manifest.AutoEvidenceLimitOverride()
}

func (p *Project) EffectiveAutoEvidenceLimit(instanceDefault int) (int, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.AutoEvidenceLimit != nil {
		return *p.AutoEvidenceLimit, model.EvidenceLimitSourceProject
	}
	if instanceDefault < 0 {
		instanceDefault = 0
	}
	return instanceDefault, model.EvidenceLimitSourceInstance
}

func ValidateAutoEvidenceLimit(limit *int) error {
	if limit != nil && *limit < 0 {
		return errors.New("auto_evidence_limit 不能是负数（0 = 不自动登记）")
	}
	return nil
}

func (p *Project) RoundTimeoutRaw() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.RoundTimeout
}

func (p *Project) PeerPolicyView() PeerPolicy {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return effectivePeerPolicy(p.PeerPolicy)
}

func (p *Project) PeerAllowed(from, to string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	pol := effectivePeerPolicy(p.PeerPolicy)
	if pol.Mode != PeerPolicyAllowlist {
		return true
	}
	for _, rule := range pol.Allow {
		if rule.From == from && rule.To == to {
			return true
		}
	}
	return false
}

func (p *Project) SetPeerPolicy(pol PeerPolicy) (PeerPolicy, error) {
	normalized, err := normalizePeerPolicy(pol)
	if err != nil {
		return PeerPolicy{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	p.PeerPolicy = &normalized
	if err := p.writeOrRestore(func() { p.PeerPolicy = before.PeerPolicy }); err != nil {
		return PeerPolicy{}, err
	}
	return effectivePeerPolicy(p.PeerPolicy), nil
}

func effectivePeerPolicy(pol *PeerPolicy) PeerPolicy {
	if pol == nil {
		return PeerPolicy{Mode: PeerPolicyOpen}
	}
	out := PeerPolicy{Mode: strings.ToLower(strings.TrimSpace(pol.Mode)), Allow: append([]PeerRule(nil), pol.Allow...)}
	if out.Mode == "" {
		out.Mode = PeerPolicyOpen
	}
	return out
}

func normalizePeerPolicy(pol PeerPolicy) (PeerPolicy, error) {
	mode := strings.ToLower(strings.TrimSpace(pol.Mode))
	switch mode {
	case "":
		mode = PeerPolicyOpen
	case PeerPolicyOpen, PeerPolicyAllowlist:
	default:
		return PeerPolicy{}, fmt.Errorf("peer_policy.mode 只能是 open 或 allowlist（收到 %q）", pol.Mode)
	}
	seen := make(map[PeerRule]bool, len(pol.Allow))
	allow := make([]PeerRule, 0, len(pol.Allow))
	for _, rule := range pol.Allow {
		from, to := strings.TrimSpace(rule.From), strings.TrimSpace(rule.To)
		if from == "" || to == "" {
			return PeerPolicy{}, errors.New("peer_policy.allow 的 from 与 to 都必填")
		}
		if from == to {
			return PeerPolicy{}, fmt.Errorf("peer_policy.allow 不允许自己发给自己：%s", from)
		}
		clean := PeerRule{From: from, To: to}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		allow = append(allow, clean)
	}
	return PeerPolicy{Mode: mode, Allow: allow}, nil
}

func (p *Project) SetNodeBinding(nodes []string, def string) error {
	seen := make(map[string]bool, len(nodes))
	clean := make([]string, 0, len(nodes))
	for _, id := range nodes {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	def = strings.TrimSpace(def)
	if def != "" && !seen[def] {
		return errors.New("默认节点必须在绑定列表里")
	}
	if len(clean) > 0 && def == "" {
		return errors.New("绑定了节点就要选一个默认节点")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	p.Nodes, p.DefaultNode, p.NodesConfigured = clean, def, true
	return p.writeOrRestore(func() {
		p.Nodes, p.DefaultNode, p.NodesConfigured = before.Nodes, before.DefaultNode, before.NodesConfigured
	})
}

func (p *Project) BindingConfigured() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.NodesConfigured
}

func (p *Project) LedgerPath() string    { return filepath.Join(p.Dir, "ledger.sqlite") }
func (p *Project) StatePath() string     { return filepath.Join(p.Dir, "state.md") }
func (p *Project) DecisionsPath() string { return filepath.Join(p.Dir, "decisions.jsonl") }
func (p *Project) RunsDir() string       { return filepath.Join(p.Dir, "runs") }

type Manager struct {
	Root string

	pooled bool

	skipped []SkippedProject

	mu   sync.RWMutex
	byID map[string]*Project
	ids  []string
}

type SkippedProject struct {
	ID  string `json:"id"`
	Dir string `json:"dir"`
	Err string `json:"error"`
}

func (m *Manager) Skipped() []SkippedProject {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]SkippedProject(nil), m.skipped...)
}

func (m *Manager) SkippedProject(id string) (SkippedProject, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.skipped {
		if s.ID == id {
			return s, true
		}
	}
	return SkippedProject{}, false
}

func Open(root string) (*Manager, error) { return openManager(root, false) }

func OpenPooled(root string) (*Manager, error) { return openManager(root, true) }

func openManager(root string, pooled bool) (*Manager, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	m := &Manager{Root: root, pooled: pooled, byID: map[string]*Project{}}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		p, err := load(root, e.Name(), pooled)
		if err != nil {
			dir := filepath.Join(root, e.Name())
			log.Printf("project %s 未加载（%s）：%v；目录保留原样，其它项目照常启动", e.Name(), dir, err)
			m.skipped = append(m.skipped, SkippedProject{ID: e.Name(), Dir: dir, Err: err.Error()})
			continue
		}
		m.byID[p.ID] = p
		m.ids = append(m.ids, p.ID)
	}
	m.sort()
	return m, nil
}

func openLedger(path string, pooled bool) (*store.Store, error) {
	if pooled {
		return store.OpenSQLitePooled(path)
	}
	return store.OpenSQLite(path)
}

func ParseManifest(raw []byte) (Manifest, error) {
	var m *Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("项目清单不是合法 JSON：%w", err)
	}
	if m == nil {
		return Manifest{}, errors.New("project.json 必须是 JSON 对象")
	}
	if m.Kind != KindPentest {
		return Manifest{}, fmt.Errorf("项目类型无效：仅支持 %s（收到 %q）", KindPentest, m.Kind)
	}
	if m.Created.IsZero() {
		return Manifest{}, errors.New("项目清单缺少创建时间")
	}
	if err := ValidateAutoEvidenceLimit(m.AutoEvidenceLimit); err != nil {
		return Manifest{}, err
	}
	return *m, nil
}

func load(root, dir string, pooled bool) (*Project, error) {
	d := filepath.Join(root, dir)
	if _, err := os.Stat(filepath.Join(d, "ledger.sqlite")); err != nil {
		return nil, fmt.Errorf("project %s requires a current SQLite ledger: %w", dir, err)
	}
	p := &Project{Dir: d, CaseDir: filepath.Join(d, "cases")}
	raw, err := os.ReadFile(filepath.Join(d, ManifestFile))
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("project %s 缺少 %s：目录不完整，请从备份恢复清单", dir, ManifestFile)
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s：%w", filepath.Join(d, ManifestFile), err)
	}
	p.Manifest, err = ParseManifest(raw)
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", dir, err)
	}
	p.ID = dir
	if p.Name == "" {
		p.Name = p.ID
	}
	st, err := openLedger(p.LedgerPath(), pooled)
	if err != nil {
		return nil, err
	}
	p.Store = st
	if err := os.MkdirAll(p.CaseDir, 0o755); err != nil {
		_ = st.Close()
		return nil, err
	}
	return p, nil
}

func (m *Manager) sort() {
	sort.SliceStable(m.ids, func(i, j int) bool {
		a, b := m.byID[m.ids[i]], m.byID[m.ids[j]]
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		return a.ID < b.ID
	})
}

func (m *Manager) All() []*Project {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Project, 0, len(m.ids))
	for _, id := range m.ids {
		out = append(out, m.byID[id])
	}
	return out
}

func (m *Manager) Get(id string) *Project {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.byID[id]
}

func (m *Manager) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.ids)
}

func (m *Manager) First() *Project {
	all := m.All()
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func (m *Manager) Create(name, scope string) (*Project, error) {
	return m.CreateWithKind(name, scope, KindPentest)
}

func (m *Manager) CreateWithKind(name, scope, kind string) (*Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("项目名不能为空")
	}
	normalized, reason := NormalizeKind(kind)
	if reason != "" {
		return nil, errors.New(reason)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.create(m.uniqueID(newProjectID()), name, scope, normalized)
}

func newProjectID() string {
	return "p-" + store.NewCode(6)
}

func (m *Manager) create(id, name, scope, kind string) (*Project, error) {
	return m.createWithKind(id, name, scope, kind, (*Project).write)
}

func (m *Manager) createWith(id, name, scope string, writeManifest func(*Project) error) (*Project, error) {
	return m.createWithKind(id, name, scope, KindPentest, writeManifest)
}

func (m *Manager) createWithKind(id, name, scope, kind string, writeManifest func(*Project) error) (*Project, error) {
	d := filepath.Join(m.Root, id)
	if err := os.Mkdir(d, 0o755); err != nil {
		return nil, fmt.Errorf("创建项目目录 %s：%w", d, err)
	}
	discard := func(cause error) error {
		if rmErr := os.RemoveAll(d); rmErr != nil {
			return errors.Join(cause, fmt.Errorf("清理目录 %s：%w", d, rmErr))
		}
		return cause
	}
	if err := os.Mkdir(filepath.Join(d, "cases"), 0o755); err != nil {
		return nil, discard(fmt.Errorf("创建案件目录：%w", err))
	}
	p := &Project{
		Manifest: Manifest{ID: id, Name: name, Kind: kind, Scope: strings.TrimSpace(scope), Created: time.Now()},
		Dir:      d,
		CaseDir:  filepath.Join(d, "cases"),
	}
	st, err := openLedger(p.LedgerPath(), m.pooled)
	if err != nil {
		return nil, discard(fmt.Errorf("打开项目账本：%w", err))
	}
	p.Store = st
	if err := writeManifest(p); err != nil {
		cause := fmt.Errorf("写项目清单 %s：%w", filepath.Join(d, ManifestFile), err)
		var closeErr error
		if cerr := st.Close(); cerr != nil {
			closeErr = fmt.Errorf("关闭账本：%w", cerr)
		}
		if rmErr := os.RemoveAll(d); rmErr != nil {
			return nil, errors.Join(cause, closeErr, fmt.Errorf("清理目录 %s：%w", d, rmErr))
		}
		return nil, errors.Join(cause, closeErr)
	}
	m.byID[id] = p
	m.ids = append(m.ids, id)
	m.sort()
	return p, nil
}

func (m *Manager) uniqueID(base string) string {
	if base == "" {
		base = "prj"
	}
	if _, taken := m.byID[base]; !taken {
		if _, err := os.Stat(filepath.Join(m.Root, base)); os.IsNotExist(err) {
			return base
		}
	}
	for i := 0; i < 64; i++ {
		id := base + "-" + store.NewCode(6)
		if _, taken := m.byID[id]; taken {
			continue
		}
		if _, err := os.Stat(filepath.Join(m.Root, id)); os.IsNotExist(err) {
			return id
		}
	}
	return base + "-" + store.NewCode(6)
}

func (m *Manager) Adopt(id string) (*Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[id]; ok {
		return nil, fmt.Errorf("项目已打开：%s", id)
	}
	p, err := load(m.Root, id, m.pooled)
	if err != nil {
		return nil, err
	}
	m.byID[p.ID] = p
	m.ids = append(m.ids, p.ID)
	m.sort()
	return p, nil
}

func (m *Manager) Remove(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[id]; !ok {
		return
	}
	delete(m.byID, id)
	for i, v := range m.ids {
		if v == id {
			m.ids = append(m.ids[:i], m.ids[i+1:]...)
			break
		}
	}
}

func (m *Manager) SetScope(id, scope string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return fmt.Errorf("没有这个项目：%s", id)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	p.Scope = strings.TrimSpace(scope)
	if p.Scope != before.Scope {
		p.ScopeUpdatedAt = time.Now().UTC()
	}
	return p.writeOrRestore(func() { p.Manifest = before })
}

func (m *Manager) SetDescription(id, description string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return fmt.Errorf("没有这个项目：%s", id)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	p.Description = strings.TrimSpace(description)
	if p.Description != before.Description {
		p.ScopeUpdatedAt = time.Now().UTC()
	}
	return p.writeOrRestore(func() { p.Manifest = before })
}

func (p *Project) BriefRevision() time.Time {
	return p.BriefRevisedAt()
}

func (m *Manager) SetMaxRuns(id string, limit *int) error {
	return m.UpdateSettings(id, SettingsUpdate{SetMaxRuns: true, MaxRuns: limit})
}

func (m *Manager) SetAutoEvidenceLimit(id string, limit *int) error {
	return m.UpdateSettings(id, SettingsUpdate{SetAutoEvidenceLimit: true, AutoEvidenceLimit: limit})
}

func ParseRoundTimeout(raw string) (time.Duration, bool, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, false, fmt.Errorf("round_timeout 不是合法时长（如 15m / 90s / 0）：%q", s)
	}
	if d < 0 {
		return 0, false, errors.New("round_timeout 不能是负数（0 = 不限）")
	}
	return d, true, nil
}

func (m *Manager) SetRoundTimeout(id, raw string) error {
	return m.UpdateSettings(id, SettingsUpdate{RoundTimeout: &raw})
}

var ErrProjectNotFound = errors.New("没有这个项目")

type SettingsUpdate struct {
	SetMaxRuns           bool
	MaxRuns              *int
	RoundTimeout         *string
	SetAutoEvidenceLimit bool
	AutoEvidenceLimit    *int
}

func (u SettingsUpdate) empty() bool {
	return !u.SetMaxRuns && u.RoundTimeout == nil && !u.SetAutoEvidenceLimit
}

func (m *Manager) UpdateSettings(id string, update SettingsUpdate) error {
	timeout := ""
	if update.RoundTimeout != nil {
		timeout = strings.TrimSpace(*update.RoundTimeout)
		if _, _, err := ParseRoundTimeout(timeout); err != nil {
			return err
		}
	}
	if update.SetAutoEvidenceLimit {
		if err := ValidateAutoEvidenceLimit(update.AutoEvidenceLimit); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return fmt.Errorf("%w：%s", ErrProjectNotFound, id)
	}
	if update.empty() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.Manifest
	if update.SetMaxRuns {
		if update.MaxRuns == nil {
			p.MaxRuns = nil
		} else {
			v := *update.MaxRuns
			p.MaxRuns = &v
		}
	}
	if update.RoundTimeout != nil {
		p.RoundTimeout = timeout
	}
	if update.SetAutoEvidenceLimit {
		if update.AutoEvidenceLimit == nil {
			p.AutoEvidenceLimit = nil
		} else {
			v := *update.AutoEvidenceLimit
			p.AutoEvidenceLimit = &v
		}
	}
	return p.writeOrRestore(func() {
		p.MaxRuns, p.RoundTimeout, p.AutoEvidenceLimit = before.MaxRuns, before.RoundTimeout, before.AutoEvidenceLimit
	})
}

var manifestCommitForTest atomic.Pointer[func(*Project, func() error) error]

func SetManifestCommitForTests(fn func(*Project, func() error) error) (restore func()) {
	if fn == nil {
		prev := manifestCommitForTest.Swap(nil)
		return func() { manifestCommitForTest.Store(prev) }
	}
	prev := manifestCommitForTest.Swap(&fn)
	return func() { manifestCommitForTest.Store(prev) }
}

func (p *Project) writeOrRestore(restore func()) error {
	commit := p.write
	if wrap := manifestCommitForTest.Load(); wrap != nil {
		commit = func() error { return (*wrap)(p, p.write) }
	}
	if err := commit(); err != nil {
		restore()
		return err
	}
	return nil
}

func (p *Project) write() error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	b, err := json.MarshalIndent(&p.Manifest, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(p.Dir, ManifestFile)
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
