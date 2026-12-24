package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
)

type Spec struct {
	ID    string            `json:"id"`
	Note  string            `json:"note,omitempty"`
	AOP   string            `json:"aop,omitempty"`
	Token string            `json:"token,omitempty"`
	Agent string            `json:"agent,omitempty"`
	Audit bool              `json:"audit,omitempty"`
	Bin   string            `json:"bin,omitempty"`
	Args  []string          `json:"args,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
}

type Registry struct {
	specs map[string]Spec
	order []string
	def   string
	path  string

	llmMu   sync.RWMutex
	llmEnv  []string
	llmArgs []string

	localID       string
	discoveryMu   sync.Mutex
	discovered    map[string]Spec
	discoveryInfo map[string]executor.NodeInfo
	discoveryAt   time.Time
}

func (r *Registry) SetLocalID(id string) { r.localID = strings.TrimSpace(id) }

func (r *Registry) LocalID() string { return r.localID }

func (r *Registry) SetLLM(env, args []string) {
	r.llmMu.Lock()
	r.llmEnv = append([]string(nil), env...)
	r.llmArgs = append([]string(nil), args...)
	r.llmMu.Unlock()
}

func (r *Registry) llm() (env, args []string) {
	r.llmMu.RLock()
	defer r.llmMu.RUnlock()
	return append([]string(nil), r.llmEnv...), append([]string(nil), r.llmArgs...)
}

func New(specs []Spec, def string) (*Registry, error) {
	if len(specs) == 0 {
		return nil, errors.New("一个节点都没有：本机宿主没起来，也没有 nodes.json")
	}
	r := &Registry{specs: make(map[string]Spec, len(specs))}
	for _, s := range specs {
		s.ID = strings.TrimSpace(s.ID)
		if s.ID == "" {
			return nil, errors.New("节点缺 id")
		}
		if _, dup := r.specs[s.ID]; dup {
			return nil, fmt.Errorf("节点 id 重复：%s", s.ID)
		}
		if s.Audit {
			if strings.TrimSpace(s.Bin) == "" {
				return nil, fmt.Errorf("审计节点 %s 缺 bin", s.ID)
			}
			if strings.TrimSpace(s.AOP) != "" {
				return nil, fmt.Errorf("节点 %s 既是 audit 又是 aop：cyber-audit 是本地进程，不通过宿主跑", s.ID)
			}
		} else {
			if strings.TrimSpace(s.AOP) == "" {
				if strings.TrimSpace(s.Bin) != "" {
					return nil, fmt.Errorf("节点 %s 只写了 bin：spawn 已移除，执行节点必须是 aop 宿主（本机也由控制台自动起 Hub + scan）", s.ID)
				}
				return nil, fmt.Errorf("节点 %s 缺 aop：执行节点必须是 harness 宿主", s.ID)
			}
			if strings.TrimSpace(s.Bin) != "" || len(s.Args) > 0 || len(s.Env) > 0 {
				return nil, fmt.Errorf("节点 %s 同时写了 aop 和 bin/args/env：执行节点由宿主运行，这些字段只属于 audit", s.ID)
			}
		}
		r.specs[s.ID] = s
		r.order = append(r.order, s.ID)
	}
	if def == "" {
		def = r.order[0]
	}
	if _, ok := r.specs[def]; !ok {
		return nil, fmt.Errorf("默认节点 %s 不在列表里", def)
	}
	r.def = def
	return r, nil
}

type File struct {
	Default string `json:"default"`
	Nodes   []Spec `json:"nodes"`
}

func Read(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("%s 不是合法的节点文件：%w", path, err)
	}
	f.Nodes = absolutize(f.Nodes, filepath.Dir(path))
	return f, nil
}

func Load(path string) (*Registry, error) {
	f, err := Read(path)
	if err != nil {
		return nil, err
	}
	r, err := New(f.Nodes, f.Default)
	if err != nil {
		return nil, fmt.Errorf("%s：%w", path, err)
	}
	r.path = path
	return r, nil
}

func absolutize(specs []Spec, base string) []Spec {
	out := make([]Spec, len(specs))
	copy(out, specs)
	for i := range out {
		p := strings.TrimSpace(out[i].Bin)
		if p == "" {
			continue
		}
		target := p
		if !filepath.IsAbs(p) {
			if base != "" {
				target = filepath.Join(base, p)
			}
			if abs, err := filepath.Abs(target); err == nil {
				target = abs
			}
		}
		out[i].Bin = executor.NormalizePath(target)
	}
	return out
}

func (r *Registry) Missing() []string {
	var out []string
	for _, id := range r.order {
		s := r.specs[id]
		if s.AOP != "" {
			continue
		}
		if st, err := os.Stat(s.Bin); err != nil || st.IsDir() {
			label := s.Bin
			if strings.TrimSpace(label) == "" {
				label = "没配 bin"
			}
			out = append(out, id+" ("+label+")")
		}
	}
	return out
}

func (r *Registry) Default() string { return r.def }

func (r *Registry) Path() string { return r.path }

func (r *Registry) IDs() []string { return append([]string(nil), r.order...) }

func (r *Registry) Spec(id string) (Spec, bool) {
	s, ok := r.specs[id]
	if !ok {
		r.discoveryMu.Lock()
		defer r.discoveryMu.Unlock()
		s, ok = r.discovered[id]
	}
	return s, ok
}

func (r *Registry) Resolve(requested string) string {
	if s := strings.TrimSpace(requested); s != "" {
		return s
	}
	return r.def
}

func (r *Registry) TerminalEndpoint(id string) (baseURL, token, agent string, ok bool) {
	s, found := r.Spec(strings.TrimSpace(id))
	if !found || s.AOP == "" {
		return "", "", "", false
	}
	agent = strings.TrimSpace(s.Agent)
	return s.AOP, s.Token, agent, true
}

func (r *Registry) Infos() []executor.NodeInfo {
	out := make([]executor.NodeInfo, 0, len(r.order))
	for _, id := range r.order {
		s := r.specs[id]
		info := executor.NodeInfo{ID: id, Note: s.Note, Default: id == r.def}
		if s.AOP != "" {
			info.Transport, info.Endpoint = "aop", s.AOP
		} else {
			info.Transport, info.Bin = "audit", s.Bin
		}
		out = append(out, info)
	}
	r.discoveryMu.Lock()
	var dynamic []executor.NodeInfo
	for _, info := range r.discoveryInfo {
		dynamic = append(dynamic, info)
	}
	r.discoveryMu.Unlock()
	sort.Slice(dynamic, func(i, j int) bool { return dynamic[i].ID < dynamic[j].ID })
	out = append(out, dynamic...)
	return out
}

func (r *Registry) RefreshNodes(ctx context.Context) error {
	r.discoveryMu.Lock()
	defer r.discoveryMu.Unlock()
	if time.Since(r.discoveryAt) < 3*time.Second {
		return nil
	}
	base, ok := r.specs[r.localID]
	if !ok || base.AOP == "" {
		return nil
	}
	agents, err := aop.New(base.AOP, base.Token).Agents(ctx)
	if err != nil {
		return err
	}
	if r.discovered == nil {
		r.discovered = map[string]Spec{}
		r.discoveryInfo = map[string]executor.NodeInfo{}
	}
	for id, info := range r.discoveryInfo {
		online := false
		ready := false
		info.Online = &online
		info.Ready = &ready
		r.discoveryInfo[id] = info
	}
	for _, agent := range agents {
		if agent.ID == base.Agent || agent.Name == base.Agent {
			continue
		}
		if agent.ID == "" {
			continue
		}
		id := "scan_" + agent.ID
		duplicate := false
		for _, spec := range r.specs {
			if spec.AOP == base.AOP && (spec.Agent == agent.ID || spec.Agent == agent.Name) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		r.discovered[id] = Spec{ID: id, AOP: base.AOP, Token: base.Token, Agent: agent.ID, Note: agent.Name}
		online, ready := true, agent.Bound && agent.ConfigError == ""
		r.discoveryInfo[id] = executor.NodeInfo{ID: id, Agent: agent.ID, Name: agent.Name, Online: &online, Ready: &ready, WorkingDir: agent.WorkingDir, Model: agent.Model, ConfigError: agent.ConfigError, Transport: "aop", Endpoint: base.AOP, Note: agent.Name}
	}
	r.discoveryAt = time.Now()
	return nil
}

func (r *Registry) Executor(timeout time.Duration) executor.Executor {
	return &Router{reg: r, timeout: timeout}
}

type Router struct {
	reg     *Registry
	timeout time.Duration
}

func (r *Router) Name() string {
	return "nodes(" + strings.Join(r.reg.IDs(), ",") + ")"
}

func (r *Router) Nodes() []executor.NodeInfo { return r.reg.Infos() }

func (r *Router) RefreshNodes(ctx context.Context) error { return r.reg.RefreshNodes(ctx) }

func (r *Router) ResolveNode(requested string) string { return r.reg.Resolve(requested) }

func (r *Router) TerminalEndpoint(nodeID string) (baseURL, token, agent string, ok bool) {
	return r.reg.TerminalEndpoint(nodeID)
}

func (r *Router) CanResume(node, workDir string) bool {
	id := r.reg.Resolve(node)
	session, ok := aopexec.ReadSession(workDir)
	if !ok {
		return false
	}
	endpoint, _, agent, ok := r.reg.TerminalEndpoint(id)
	return ok && strings.TrimRight(session.URL, "/") == strings.TrimRight(endpoint, "/") && (agent == "" || session.Agent == "" || agent == session.Agent)
}

func (r *Router) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	id := r.reg.Resolve(req.Node)
	req.Node = id

	spec, exists := r.reg.Spec(id)
	if !exists {
		return executor.Result{ExitCode: -1}, fmt.Errorf("节点 %s 不存在；不会回退到默认节点", id)
	}
	llmEnv, llmArgs := r.reg.llm()
	switch {
	case spec.Audit:
		ex := executor.Audit{
			Bin:     spec.Bin,
			Extra:   append(append([]string{}, llmArgs...), spec.Args...),
			Env:     append(envList(spec.Env), llmEnv...),
			Timeout: r.timeout,
		}
		res, err := ex.Run(ctx, req, emit)
		if err != nil {
			return res, fmt.Errorf("节点 %s（audit %s）：%w", id, spec.Bin, err)
		}
		return res, nil
	case spec.AOP != "":
		ex := aopexec.Executor{BaseURL: spec.AOP, Token: spec.Token, Agent: spec.Agent, Timeout: r.timeout}
		res, err := ex.Run(ctx, req, emit)
		if err != nil {
			return res, fmt.Errorf("节点 %s（AOP %s）：%w", id, spec.AOP, err)
		}
		return res, nil
	default:
		return executor.Result{ExitCode: -1}, fmt.Errorf("节点 %s 没有 aop 也不是 audit：不能执行", id)
	}
}

func envList(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
