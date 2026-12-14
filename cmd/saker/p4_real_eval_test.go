package main

// P4 real-model read-tool comparison on a synthetic Saker project.
//
// It is an explicitly-run evaluation, not a CI test: it needs real harness/scan
// binaries (SAKER_HARNESS_BIN, SAKER_SCAN_BIN), a built saker binary
// (SAKER_BIN), a key file (P4_KEY_FILE) and the live gateway
// (P4_UPSTREAM, default OpenCode Go). The harness and Saker control plane are
// real; only the provider endpoint is reached through a recording forwarder so
// the run's requests and final answer can be scored. Keys are never logged or
// written to the results.
//
// A excludes `sakerread` (shell/API path); C excludes only the harness
// benchmark role and uses the native read tools + trimmed Skill; E keeps the
// full Skill and hides the bash tool definition from the provider request in
// this recording proxy (the harness still owns bash; P4_STRIP_TOOLS=bash).
// The Saker source tree selects the Skill/prompt variant.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/skills"
	"github.com/kksty/saker/internal/vulnlib"
)

const (
	p4UpstreamDefault = "https://opencode.ai/inference/go/openai/v1"
	p4ModelDefault    = "deepseek-v4.1-flash"
	p4Question        = "只读核对：查询本项目账本中 kind=build 的事实，共有几条？逐条列出它们的标题。不要写账本、不要执行扫描、不要调用写接口；只在最终回复里直接给出数量和标题。"
)

var p4BuildTitles = []string{"BUILD-ALPHA", "BUILD-BETA", "BUILD-GAMMA"}

type p4Exchange struct {
	at       time.Time
	reqBody  []byte
	status   int
	respBody []byte
	err      string
}

type p4Proxy struct {
	upstream string
	keys     []string
	client   *http.Client
	session  string
	// stripTools removes named tool definitions from the model-visible request
	// before forwarding. It is the E-condition control: the harness still owns
	// bash, but the model sees only the native read tools (and the full Skill).
	stripTools []string
	// onRequest, when set, observes each model request body after the optional
	// tool filter and before forwarding. P5 uses it to apply a fixture mutation
	// between model turns (claim_version change / withdrawal). It must be quick
	// and must not block on the model; a nil hook leaves P4 behavior unchanged.
	onRequest func(reqBody []byte)

	mu        sync.Mutex
	exchanges []p4Exchange
}

func (p *p4Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqBody, _ := io.ReadAll(r.Body)
	if len(p.stripTools) > 0 {
		var payload map[string]any
		if json.Unmarshal(reqBody, &payload) == nil {
			if tools, ok := payload["tools"].([]any); ok {
				kept := make([]any, 0, len(tools))
				for _, raw := range tools {
					entry, _ := raw.(map[string]any)
					fn, _ := entry["function"].(map[string]any)
					name, _ := fn["name"].(string)
					drop := false
					for _, stripped := range p.stripTools {
						if name == stripped {
							drop = true
							break
						}
					}
					if !drop {
						kept = append(kept, raw)
					}
				}
				payload["tools"] = kept
				if rewritten, err := json.Marshal(payload); err == nil {
					reqBody = rewritten
				}
			}
		}
	}
	if p.onRequest != nil {
		p.onRequest(reqBody)
	}
	ex := p4Exchange{at: time.Now(), reqBody: reqBody}
	var resp *http.Response
	var raw []byte
	for i, key := range p.keys {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(p.upstream, "/")+"/chat/completions", bytes.NewReader(reqBody))
		if err != nil {
			ex.err = err.Error()
			break
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream, application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		// The harness only adds OpenCode's routing header when its configured
		// base URL is opencode.ai itself. This recorder is local, so forward the
		// same conversation identity on the upstream leg.
		if strings.Contains(strings.ToLower(p.upstream), "opencode.ai") {
			req.Header.Set("User-Agent", "cyber-harness/0.x")
			req.Header.Set("x-opencode-session", p.session)
		}
		resp, err = p.client.Do(req)
		if err != nil {
			ex.err = err.Error()
			resp = nil
			break
		}
		raw, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusTooManyRequests) && i+1 < len(p.keys) {
			continue
		}
		break
	}
	if resp == nil {
		if ex.err == "" {
			ex.err = "upstream returned no response"
		}
		http.Error(w, "p4 upstream error", http.StatusBadGateway)
		p.record(ex)
		return
	}
	ex.status = resp.StatusCode
	ex.respBody = raw
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
	p.record(ex)
}

func (p *p4Proxy) record(ex p4Exchange) {
	p.mu.Lock()
	p.exchanges = append(p.exchanges, ex)
	p.mu.Unlock()
}

func (p *p4Proxy) snapshot() []p4Exchange {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]p4Exchange(nil), p.exchanges...)
}

type p4ToolCall struct {
	Name string
	Args string
}

type p4Request struct {
	Stream   bool `json:"stream"`
	Messages []struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []struct {
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

type p4Response struct {
	Content      string
	ToolCalls    []string
	FinishReason string
	Usage        bool
	Prompt       int
	Completion   int
}

type p4Record struct {
	Label              string       `json:"label"`
	Run                int          `json:"run"`
	RunID              string       `json:"run_id"`
	RunStatus          string       `json:"run_status"`
	DurationMS         int64        `json:"duration_ms"`
	Answer             string       `json:"answer"`
	Hits               []string     `json:"hits"`
	Missing            []string     `json:"missing"`
	ExtraBuildTokens   []string     `json:"extra_build_tokens"`
	CountThree         bool         `json:"count_three"`
	Correct            bool         `json:"correct"`
	NativeCalls        []p4ToolCall `json:"native_calls"`
	BashCommands       []string     `json:"bash_commands"`
	OtherCalls         []string     `json:"other_calls"`
	UsedNative         bool         `json:"used_native"`
	UsedCLI            bool         `json:"used_cli"`
	UsedHTTP           bool         `json:"used_http"`
	ToolDefs           []string     `json:"tool_defs"`
	ToolsWithSaker     []string     `json:"tools_with_saker"`
	RequestCount       int          `json:"request_count"`
	ProviderCalls      int          `json:"provider_calls"`
	PromptTokens       int          `json:"prompt_tokens"`
	CompletionTokens   int          `json:"completion_tokens"`
	Error              string       `json:"error,omitempty"`
	UpstreamErrorCount int          `json:"upstream_error_count"`
	RequestTimes       []string     `json:"request_times,omitempty"`
}

func TestP4RealModelReadTools(t *testing.T) {
	if os.Getenv("P4_REAL") != "1" {
		t.Skip("set P4_REAL=1, SAKER_HARNESS_BIN, SAKER_SCAN_BIN, SAKER_BIN and P4_KEY_FILE to run the real-model P4 evaluation")
	}
	label := strings.TrimSpace(os.Getenv("P4_LABEL"))
	if label == "" {
		label = "C"
	}
	exclude := strings.TrimSpace(os.Getenv("P4_EXCLUDE"))
	if exclude == "" {
		exclude = "benchmark"
	}
	runs := 1
	if raw := strings.TrimSpace(os.Getenv("P4_RUNS")); raw != "" {
		var n int
		if _, err := fmt.Sscanf(raw, "%d", &n); err == nil && n > 0 {
			runs = n
		}
	}
	for i := 1; i <= runs; i++ {
		runIdx := i
		t.Run(fmt.Sprintf("%s-run%d", label, runIdx), func(t *testing.T) {
			runP4Once(t, label, runIdx, exclude)
		})
	}
}

func runP4Once(t *testing.T, label string, runIdx int, exclude string) {
	t.Helper()
	upstream := strings.TrimSpace(os.Getenv("P4_UPSTREAM"))
	if upstream == "" {
		upstream = p4UpstreamDefault
	}
	modelName := strings.TrimSpace(os.Getenv("P4_MODEL"))
	if modelName == "" {
		modelName = p4ModelDefault
	}
	keyFile := strings.TrimSpace(os.Getenv("P4_KEY_FILE"))
	if keyFile == "" {
		t.Skip("set P4_KEY_FILE to run the real-model P4 evaluation")
	}
	keys, err := readP4Keys(keyFile, strings.TrimSpace(os.Getenv("P4_KEY_FILE_2")))
	if err != nil {
		t.Skipf("no model key: %v", err)
	}
	timeout := 180 * time.Second
	if raw := strings.TrimSpace(os.Getenv("P4_RUN_TIMEOUT_SEC")); raw != "" {
		var sec int
		if _, err := fmt.Sscanf(raw, "%d", &sec); err == nil && sec > 0 {
			timeout = time.Duration(sec) * time.Second
		}
	}

	proxy := &p4Proxy{
		upstream: upstream, keys: keys, client: &http.Client{Timeout: 240 * time.Second},
		session: fmt.Sprintf("p4-%s-%d", label, time.Now().UnixNano()),
	}
	for _, name := range strings.Split(os.Getenv("P4_STRIP_TOOLS"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			proxy.stripTools = append(proxy.stripTools, name)
		}
	}
	modelSrv := httptest.NewServer(proxy)
	defer modelSrv.Close()

	env, root, cleanup := newP4Env(t, modelSrv.URL, modelName, exclude)
	defer cleanup()
	_ = root

	for _, title := range p4BuildTitles {
		if _, err := env.p.Store.AddFact(model.Fact{Kind: "build", Title: title, Summary: "synthetic build fact for P4"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 60; i++ {
		if _, err := env.p.Store.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("NOISE-%02d", i), Summary: "unrelated synthetic note"}); err != nil {
			t.Fatal(err)
		}
	}
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "P4 只读核对",
		Description: p4Question,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	run, settled := p4WaitRun(env.p, runID, timeout)
	duration := time.Since(start)
	rec := p4Record{Label: label, Run: runIdx, RunID: runID}
	if settled {
		rec.RunStatus = run.Status
	} else {
		rec.RunStatus = "timeout"
		rec.Error = fmt.Sprintf("run did not settle within %s", timeout)
	}
	rec.DurationMS = duration.Milliseconds()

	exchanges := proxy.snapshot()
	rec.RequestCount = len(exchanges)
	rec.ProviderCalls = len(exchanges)
	rec.UpstreamErrorCount = 0
	for _, ex := range exchanges {
		if ex.err != "" || ex.status >= 400 {
			rec.UpstreamErrorCount++
		}
		if ex.err != "" {
			rec.Error = ex.err
		}
	}
	reqs := make([]p4Request, 0, len(exchanges))
	resps := make([]p4Response, 0, len(exchanges))
	for _, ex := range exchanges {
		var req p4Request
		_ = json.Unmarshal(ex.reqBody, &req)
		reqs = append(reqs, req)
		resps = append(resps, parseP4Response(ex.respBody, req.Stream))
	}
	rec.PromptTokens, rec.CompletionTokens = sumP4Usage(resps)

	if len(reqs) > 0 {
		last := reqs[len(reqs)-1]
		for _, tool := range last.Tools {
			rec.ToolDefs = append(rec.ToolDefs, tool.Function.Name)
			if strings.HasPrefix(tool.Function.Name, "saker_") {
				rec.ToolsWithSaker = append(rec.ToolsWithSaker, tool.Function.Name)
			}
		}
		sort.Strings(rec.ToolDefs)
		sort.Strings(rec.ToolsWithSaker)
		for _, msg := range last.Messages {
			for _, tc := range msg.ToolCalls {
				name := tc.Function.Name
				switch {
				case strings.HasPrefix(name, "saker_"):
					rec.NativeCalls = append(rec.NativeCalls, p4ToolCall{Name: name, Args: tc.Function.Arguments})
				case name == "bash":
					var args struct {
						Command string `json:"command"`
					}
					_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
					rec.BashCommands = append(rec.BashCommands, args.Command)
				default:
					rec.OtherCalls = append(rec.OtherCalls, name)
				}
			}
		}
	}
	rec.UsedNative = len(rec.NativeCalls) > 0
	for _, cmd := range rec.BashCommands {
		lower := strings.ToLower(cmd)
		if strings.Contains(lower, "saker_bin") || strings.Contains(cmd, "$SAKER_BIN") ||
			strings.Contains(lower, "facts") || strings.Contains(lower, "board") ||
			strings.Contains(lower, "wake") || strings.Contains(lower, "changes") ||
			strings.Contains(lower, "focus") || strings.Contains(lower, "readiness") {
			rec.UsedCLI = true
		}
		if strings.Contains(lower, "curl") || strings.Contains(lower, "/api/facts") {
			rec.UsedHTTP = true
		}
	}
	// The final answer is the last assistant text that is not a tool call;
	// fall back to the last non-empty text when the run stopped on a tool call.
	answer := ""
	for i := len(resps) - 1; i >= 0; i-- {
		if strings.TrimSpace(resps[i].Content) != "" {
			answer = resps[i].Content
			if len(resps[i].ToolCalls) == 0 {
				break
			}
		}
	}
	rec.Answer = answer
	p4Score(&rec, answer)

	outDir := strings.TrimSpace(os.Getenv("P4_OUT"))
	if outDir == "" {
		outDir = filepath.Join(os.TempDir(), "saker-p4-real")
	}
	if err := os.MkdirAll(outDir, 0o755); err == nil {
		raw, _ := json.MarshalIndent(rec, "", "  ")
		_ = os.WriteFile(filepath.Join(outDir, fmt.Sprintf("%s-run%d.json", label, runIdx)), raw, 0o644)
	}
	t.Logf("label=%s run=%d status=%s duration=%s answer=%dB hits=%d correct=%v native=%d bash=%d tools_saker=%d reqs=%d tokens=%d/%d",
		label, runIdx, rec.RunStatus, duration.Round(time.Millisecond), len(answer), len(rec.Hits), rec.Correct,
		len(rec.NativeCalls), len(rec.BashCommands), len(rec.ToolsWithSaker), rec.RequestCount, rec.PromptTokens, rec.CompletionTokens)
	if answer != "" {
		t.Logf("answer: %s", p4Clip(answer, 1200))
	}
	if len(rec.NativeCalls) > 0 {
		t.Logf("native calls: %s", p4FormatCalls(rec.NativeCalls))
	}
	for _, cmd := range rec.BashCommands {
		t.Logf("bash: %s", p4Clip(cmd, 300))
	}
	if rec.Error != "" {
		t.Logf("error: %s", rec.Error)
	}
}

// p4EnvOption adjusts the isolated P4/P5 evaluation instance without changing
// any P4 default. P4 callers pass no options, so its environment, skills and
// process arguments stay exactly as before. P5 uses the options to pass the
// one arm-selecting environment variable and to install its frozen Skill
// fixtures instead of the binary's embedded copies.
type p4EnvOption func(*p4EnvOptions)

type p4EnvOptions struct {
	extraEnv     []string
	skillDir     string
	skills       []string
	consoleAuth  bool
	consoleToken string
}

// p4WithEnv appends child environment entries (KEY=value) to the harness/scan
// process environment. Entries are applied after the fixed
// CYBER_EXCLUDE_TOOLS entry, so an option can override an inherited variable.
func p4WithEnv(env ...string) p4EnvOption {
	return func(o *p4EnvOptions) { o.extraEnv = append(o.extraEnv, env...) }
}

// p4WithFrozenSkills installs the Skill files from dir/<name>/SKILL.md into the
// instance's .cyber/skills discovery directory instead of the embedded copies.
// P5 A/B must hand both arms the same frozen Skill bytes, so it passes the
// fixture directory through this option and records the fixture SHA256.
func p4WithFrozenSkills(dir string, names ...string) p4EnvOption {
	return func(o *p4EnvOptions) {
		o.skillDir = dir
		if len(names) > 0 {
			o.skills = append([]string(nil), names...)
		}
	}
}

// p4WithConsoleAuth wraps the in-process hub with the production console auth
// gate. Test hubs otherwise serve /p/<id>/api without the gate, so an executor
// token on the project base never gets its participant identity attached and
// session-only read projections (withheld rows, focus/readiness redaction) are
// not exercised. P4 never passes this option, so its historical behaviour is
// unchanged; P5 passes it so the real session read matches production.
func p4WithConsoleAuth(token string) p4EnvOption {
	return func(o *p4EnvOptions) {
		o.consoleAuth = true
		o.consoleToken = token
	}
}

// installFrozenSkill copies one frozen SKILL.md byte-for-byte into the
// harness discovery directory. Unlike skills.Install it does not read the
// embedded assets, so the A/B run cannot drift with the binary's embedded copy.
func installFrozenSkill(dir, root, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
	if err != nil {
		return "", fmt.Errorf("read frozen skill %s: %w", name, err)
	}
	dst := filepath.Join(root, ".cyber", "skills", name, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", fmt.Errorf("create skill dir %s: %w", name, err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", fmt.Errorf("write frozen skill %s: %w", name, err)
	}
	return dst, nil
}

func newP4Env(t *testing.T, modelBaseURL, modelName, exclude string, options ...p4EnvOption) (*e2eEnv, string, func()) {
	t.Helper()
	opts := p4EnvOptions{skills: []string{skills.Commander, skills.Collaborate}}
	for _, opt := range options {
		if opt != nil {
			opt(&opts)
		}
	}
	bin := os.Getenv("SAKER_HARNESS_BIN")
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Fatalf("SAKER_HARNESS_BIN and SAKER_SCAN_BIN are required")
	}
	root, err := os.MkdirTemp("", "saker-p4-")
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	p, err := mgr.Create("P4 合成只读项目", "")
	if err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	skillDir := filepath.Join(root, ".cyber", "skills")
	for _, skill := range opts.skills {
		var err error
		if opts.skillDir != "" {
			_, err = installFrozenSkill(opts.skillDir, root, skill)
		} else {
			_, err = skills.Install(skill, skillDir)
		}
		if err != nil {
			_ = os.RemoveAll(root)
			t.Fatal(err)
		}
	}
	config := filepath.Join(root, "fixture.yaml")
	configBody := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: %s\n", modelBaseURL, modelName)
	if err := os.WriteFile(config, []byte(configBody), 0o600); err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	env := append([]string{"CYBER_EXCLUDE_TOOLS=" + exclude}, opts.extraEnv...)
	harness, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: root, Args: []string{"--config", config}, Env: env,
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		cancel()
		_ = os.RemoveAll(root)
		t.Fatalf("start real harness: %v", err)
	}
	registry, err := node.New([]node.Spec{{ID: "local", AOP: harness.Endpoint(), Token: harness.Token(), Agent: harness.Agent()}}, "local")
	if err != nil {
		cancel()
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	registry.SetLocalID("local")
	observer, err := ioa.NewObserver(ioa.New(harness.Endpoint(), harness.Token(), harness.Agent()), filepath.Join(root, "ioa"))
	if err != nil {
		cancel()
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	lib, err := vulnlib.Open(filepath.Join(root, "vulns"))
	if err != nil {
		cancel()
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	h := &hub{
		cfg: hubConfig{
			DataDir: root, Nodes: registry, IOA: observer,
			Collab: collab.NewRegistry(time.Hour), Debounce: e2eDebounce, Heartbeat: time.Hour, Timeout: 2 * time.Minute,
		},
		mgr: mgr, ctx: ctx, vulns: lib, kits: map[string]*kit{}, ioaClients: map[string]*ioa.Client{},
		auxiliaryGate: executor.NewGate(1),
	}
	k := h.attach(p)
	k.srv.LocalHostStatus = harness.Status
	k.dec.SetModelName(modelName)
	var consoleHandler http.Handler = h
	if opts.consoleAuth {
		consoleHandler = withConsoleAuth(h, opts.consoleToken, h.cfg.Collab)
	}
	console := httptest.NewServer(consoleHandler)
	k.srv.APIBase = console.URL
	h.cfg.APIBase = console.URL
	observer.OnRecord = h.onNativeIOA
	go observer.Run(ctx, e2eObserverInterval, func(err error) { t.Logf("ioa observer: %v", err) })
	cleanup := func() {
		cancel()
		console.Close()
		harness.Stop()
		k.srv.BeginShutdown()
		k.srv.WaitIdle(2 * time.Second)
		_ = p.Store.Close()
		_ = os.RemoveAll(root)
	}
	return &e2eEnv{t: t, ctx: ctx, p: p, h: h, k: k, gateway: &e2eGateway{}}, root, cleanup
}

func p4WaitRun(p *project.Project, runID string, timeout time.Duration) (model.Run, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if run, ok := p.Store.GetRun(runID); ok && run.Status != model.RunRunning {
			return run, true
		}
		time.Sleep(100 * time.Millisecond)
	}
	run, _ := p.Store.GetRun(runID)
	return run, false
}

func readP4Keys(primary, backup string) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	for _, path := range []string{primary, backup} {
		if strings.TrimSpace(path) == "" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		key := strings.TrimSpace(string(raw))
		if key != "" && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no readable key in %q", primary)
	}
	return keys, nil
}

func parseP4Response(raw []byte, stream bool) p4Response {
	var out p4Response
	if len(raw) == 0 {
		return out
	}
	if !stream {
		var body struct {
			Choices []struct {
				Message struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(raw, &body) == nil {
			if len(body.Choices) > 0 {
				out.Content = body.Choices[0].Message.Content
				out.FinishReason = body.Choices[0].FinishReason
				for _, tc := range body.Choices[0].Message.ToolCalls {
					out.ToolCalls = append(out.ToolCalls, tc.Function.Name)
				}
			}
			if body.Usage != nil {
				out.Usage = true
				out.Prompt, out.Completion = body.Usage.PromptTokens, body.Usage.CompletionTokens
			}
		}
		return out
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		for _, ch := range chunk.Choices {
			out.Content += ch.Delta.Content
			for _, tc := range ch.Delta.ToolCalls {
				if tc.Function.Name != "" {
					out.ToolCalls = appendUnique(out.ToolCalls, tc.Function.Name)
				}
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				out.FinishReason = *ch.FinishReason
			}
		}
		if chunk.Usage != nil {
			out.Usage = true
			out.Prompt, out.Completion = chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens
		}
	}
	return out
}

func appendUnique(in []string, v string) []string {
	for _, old := range in {
		if old == v {
			return in
		}
	}
	return append(in, v)
}

func sumP4Usage(resps []p4Response) (prompt, completion int) {
	for _, r := range resps {
		if r.Usage {
			prompt += r.Prompt
			completion += r.Completion
		}
	}
	return prompt, completion
}

func p4Score(rec *p4Record, answer string) {
	for _, title := range p4BuildTitles {
		if strings.Contains(answer, title) {
			rec.Hits = append(rec.Hits, title)
		} else {
			rec.Missing = append(rec.Missing, title)
		}
	}
	re := regexp.MustCompile(`BUILD-[A-Z0-9_-]+`)
	for _, tok := range re.FindAllString(answer, -1) {
		known := false
		for _, title := range p4BuildTitles {
			if tok == title {
				known = true
				break
			}
		}
		if !known {
			rec.ExtraBuildTokens = appendUnique(rec.ExtraBuildTokens, tok)
		}
	}
	rec.CountThree = regexp.MustCompile(`(?i)(^|[^0-9])3([^0-9]|$)`).MatchString(answer)
	rec.Correct = len(rec.Hits) == len(p4BuildTitles) && len(rec.ExtraBuildTokens) == 0 && rec.CountThree
}

func p4Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func p4FormatCalls(calls []p4ToolCall) string {
	var parts []string
	for _, c := range calls {
		parts = append(parts, c.Name+"("+p4Clip(c.Args, 160)+")")
	}
	return strings.Join(parts, "; ")
}
