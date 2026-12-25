package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/aop"
)

const (
	readyTimeout      = 2 * time.Minute
	readyPoll         = 250 * time.Millisecond
	maxReadyFailures  = 3
	restartBackoff    = time.Second
	restartBackoffCap = 30 * time.Second
	LocalAgent        = "local"
)

type Config struct {
	Bin              string
	NodeBin          string
	Dir              string
	Addr             string
	DB               string
	Token            string
	Env              []string
	DropEnvPrefixes  []string
	Args             []string
	HubArgs          []string
	Persist          bool
	ReadyTimeout     time.Duration
	RetryBackoff     time.Duration
	MaxReadyFailures int
	RequireProvider  bool
	AllowNotReady    bool
	Logf             func(format string, args ...any)
}

var ErrNotReady = errors.New("本机宿主未就绪")

type HostStatus struct {
	Endpoint    string `json:"endpoint"`
	PID         int    `json:"pid"`
	NodePID     int    `json:"node_pid"`
	Agent       string `json:"agent"`
	Online      bool   `json:"online"`
	Ready       bool   `json:"ready"`
	Restarts    int    `json:"restarts"`
	FailedReady int    `json:"failed_ready"`
	Unhealthy   bool   `json:"unhealthy"`
	LastError   string `json:"last_error,omitempty"`
}

type process struct {
	pid     int
	nodePID int
	done    <-chan struct{}
	wait    func() error
	kill    func()
}

func (p *process) PID() int { return p.pid }

var (
	launchProcess = func(h *Host) (*process, error) { return h.execLaunch() }
	dialHost      = func(addr, token string) agentLister { return aop.New(addr, token) }
)

type agentLister interface {
	Agents(ctx context.Context) ([]aop.Agent, error)
}

type Host struct {
	cfg   Config
	addr  string
	token string
	agent string
	db    string

	mu          sync.Mutex
	cmd         *process
	stopping    bool
	stopped     chan struct{}
	restarts    int
	failedReady int
	unhealthy   bool
	lastErr     string
	launchedAt  time.Time
	started     time.Time
	readyOnce   bool
	online      bool
	running     bool
	onReady     []func(aop.Agent)
	ctx         context.Context

	tail *tailBuffer
}

func readyAgent(agents []aop.Agent, requireProvider bool) (aop.Agent, bool) {
	a, ok := aop.Find(agents, LocalAgent)
	if !ok {
		return aop.Agent{}, false
	}
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.WorkingDir) == "" {
		return aop.Agent{}, false
	}
	if a.ConfigError != "" || requireProvider && (strings.TrimSpace(a.Provider) == "" || strings.TrimSpace(a.Model) == "") {
		return aop.Agent{}, false
	}
	return a, true
}

func sameWorkingDir(a, b string) bool {
	a, b = filepath.Clean(strings.TrimSpace(a)), filepath.Clean(strings.TrimSpace(b))
	if a == "" || b == "" || a == "." || b == "." {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (h *Host) readyTimeout() time.Duration {
	if h.cfg.ReadyTimeout > 0 {
		return h.cfg.ReadyTimeout
	}
	return readyTimeout
}

func (h *Host) initialBackoff() time.Duration {
	if h.cfg.RetryBackoff > 0 {
		return h.cfg.RetryBackoff
	}
	return restartBackoff
}

func (h *Host) maxReadyFailures() int {
	if h.cfg.MaxReadyFailures > 0 {
		return h.cfg.MaxReadyFailures
	}
	return maxReadyFailures
}

func nextBackoff(d, floor time.Duration) time.Duration {
	if d <= 0 {
		return floor
	}
	d *= 2
	if d > restartBackoffCap {
		return restartBackoffCap
	}
	return d
}

func Start(ctx context.Context, cfg Config) (*Host, error) {
	if strings.TrimSpace(cfg.Bin) == "" {
		return nil, errors.New("本地宿主缺少 cyber-harness：用 --harness 指定路径")
	}
	if st, err := os.Stat(cfg.Bin); err != nil || st.IsDir() {
		return nil, fmt.Errorf("找不到 harness 二进制：%s", cfg.Bin)
	}
	if cfg.NodeBin == "" {
		cfg.NodeBin = resolveNodeBin(cfg.Bin)
	}
	if st, err := os.Stat(cfg.NodeBin); err != nil || st.IsDir() {
		return nil, fmt.Errorf("找不到 cyber-scan：用 --scan 指定路径（Hub 与 scan 节点必须成对安装）")
	}
	if strings.TrimSpace(cfg.Dir) == "" {
		return nil, errors.New("本地宿主缺少工作目录")
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, err
		}
		token = hex.EncodeToString(buf[:])
	}
	addr, err := pickAddr(cfg.Addr)
	if err != nil {
		return nil, err
	}
	db := strings.TrimSpace(cfg.DB)
	if db == "" {
		db = filepath.Join(cfg.Dir, "host", "cyber-web.db")
	}
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		return nil, fmt.Errorf("建宿主数据目录：%w", err)
	}
	dir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("解析宿主工作目录：%w", err)
	}
	cfg.Dir = dir
	identity := sha256.Sum256([]byte(filepath.Clean(db) + "\x00" + dir))
	h := &Host{
		cfg:     cfg,
		addr:    "http://" + addr,
		token:   token,
		agent:   hex.EncodeToString(identity[:16]),
		db:      db,
		stopped: make(chan struct{}),
		started: time.Now(),
		ctx:     ctx,
		tail:    &tailBuffer{max: 12},
	}
	floor := h.initialBackoff()
	backoff := floor
	for attempt := 1; ; attempt++ {
		if err := h.launch(); err != nil {
			if h.noteReadyFailure(err) {
				return nil, fmt.Errorf("本地宿主启动失败：%w%s", err, h.diagnostic())
			}
			if !h.sleep(ctx, backoff) {
				return nil, ctx.Err()
			}
			backoff = nextBackoff(backoff, floor)
			continue
		}
		h.cfg.Logf("host_event=start bin=%s endpoint=%s dir=%s pid=%d attempt=%d",
			cfg.Bin, h.addr, cfg.Dir, h.pid(), attempt)
		readyCtx, cancel := context.WithTimeout(ctx, h.readyTimeout())
		err := h.waitReady(readyCtx)
		cancel()
		if err == nil {
			go h.watch(ctx)
			return h, nil
		}
		if h.keepModelDegraded(err) {
			go h.watch(ctx)
			return h, fmt.Errorf("%w：%v", ErrNotReady, err)
		}
		h.kill()
		h.reap()
		if h.noteReadyFailure(err) {
			if !cfg.AllowNotReady {
				return nil, fmt.Errorf("本地宿主没就绪：%w%s", err, h.diagnostic())
			}
			close(h.stopped)
			h.cfg.Logf("host_event=degraded endpoint=%s last_error=%q（控制台继续启动：可在「设置 → 模型」修好后自动重启宿主）",
				h.addr, err.Error())
			return h, fmt.Errorf("%w：%v%s", ErrNotReady, err, h.diagnostic())
		}
		if !h.sleep(ctx, backoff) {
			return nil, ctx.Err()
		}
		backoff = nextBackoff(backoff, floor)
	}
}

func (h *Host) Endpoint() string { return h.addr }

func (h *Host) BinaryPaths() (string, string) { return h.cfg.Bin, h.cfg.NodeBin }

func (h *Host) Token() string { return h.token }

func (h *Host) Agent() string { h.mu.Lock(); defer h.mu.Unlock(); return h.agent }

func (h *Host) PID() int { return h.pid() }

func (h *Host) pid() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd == nil {
		return 0
	}
	return h.cmd.pid
}

func (h *Host) Status() HostStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := HostStatus{
		Endpoint:    h.addr,
		PID:         h.cmdPIDLocked(),
		Agent:       h.agent,
		Restarts:    h.restarts,
		FailedReady: h.failedReady,
		Unhealthy:   h.unhealthy,
		LastError:   h.lastErr,
		Online:      h.online && !h.stopping,
	}
	if h.cmd != nil && h.running {
		st.NodePID = h.cmd.nodePID
	}
	if !h.running {
		st.PID = 0
	}
	st.Ready = h.readyOnce && !h.unhealthy && !h.stopping
	return st
}

func (h *Host) Ready() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.readyOnce && !h.unhealthy && !h.stopping
}

func (h *Host) cmdPIDLocked() int {
	if h.cmd == nil {
		return 0
	}
	return h.cmd.pid
}

func (h *Host) Unhealthy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.unhealthy
}

func (h *Host) AddOnReady(fn func(aop.Agent)) {
	if fn == nil {
		return
	}
	h.mu.Lock()
	h.onReady = append(h.onReady, fn)
	h.mu.Unlock()
}

func (h *Host) markReady(a aop.Agent) {
	h.mu.Lock()
	h.failedReady = 0
	h.lastErr = ""
	h.readyOnce = true
	h.agent = a.ID
	h.online = true
	launchedAt := h.launchedAt
	onReady := append([]func(aop.Agent){}, h.onReady...)
	h.mu.Unlock()
	ms := int64(0)
	if !launchedAt.IsZero() {
		ms = time.Since(launchedAt).Milliseconds()
	}
	h.cfg.Logf("host_event=ready endpoint=%s agent=%s working_dir=%s ms=%d", h.addr, a.ID, a.WorkingDir, ms)
	h.writeRecord()
	for _, fn := range onReady {
		fn(a)
	}
}

func (h *Host) noteReadyFailure(err error) bool {
	message := h.maskSecrets(err.Error())
	h.mu.Lock()
	h.failedReady++
	n := h.failedReady
	limit := h.maxReadyFailures()
	unhealthy := n >= limit
	if unhealthy {
		h.unhealthy = true
	}
	h.lastErr = message
	h.mu.Unlock()
	h.cfg.Logf("host_event=not_ready attempt=%d err=%q", n, err.Error())
	if unhealthy {
		h.cfg.Logf("host_event=unhealthy attempts=%d endpoint=%s last_error=%q", n, h.addr, err.Error())
	}
	return unhealthy
}

func (h *Host) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (h *Host) Stop() {
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		<-h.stopped
		return
	}
	h.stopping = true
	h.mu.Unlock()
	h.kill()
	<-h.stopped
	h.removeRecord()
}

func (h *Host) StopWithin(d time.Duration) bool {
	if d <= 0 {
		d = 5 * time.Second
	}
	done := make(chan struct{})
	go func() { defer close(done); h.Stop() }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		h.kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return false
	}
}

func (h *Host) isStopping() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopping
}

func (h *Host) Update(env, hubArgs, nodeArgs []string, restartRequired ...bool) bool {
	force := len(restartRequired) > 0 && restartRequired[0]
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		return false
	}
	changed := force || !equalStrings(h.cfg.Env, env) || !equalStrings(h.cfg.HubArgs, hubArgs) || !equalStrings(h.cfg.Args, nodeArgs)
	if changed {
		h.cfg.Env = append([]string(nil), env...)
		h.cfg.HubArgs = append([]string(nil), hubArgs...)
		h.cfg.Args = append([]string(nil), nodeArgs...)
	}
	cmd := h.cmd
	retry := !h.readyOnce
	revive := (changed || retry) && h.unhealthy
	if changed || retry {
		h.readyOnce = false
		h.online = false
	}
	ctx := h.ctx
	if revive {
		h.unhealthy = false
		h.failedReady = 0
		h.lastErr = ""
		h.stopped = make(chan struct{})
	}
	h.mu.Unlock()
	if !changed && !retry {
		return false
	}
	if revive {
		h.cfg.Logf("host: 配置变更，按新配置重新监督已停止的宿主")
		if ctx != nil {
			go h.watch(ctx)
		} else {
			h.kill()
		}
		return true
	}
	if cmd == nil {
		return true
	}
	h.cfg.Logf("host: 配置变更，重启本机宿主")
	cmd.kill()
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (h *Host) launch() error {
	proc, err := launchProcess(h)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.cmd = proc
	h.running = true
	h.online = false
	h.readyOnce = false
	h.launchedAt = time.Now()
	h.mu.Unlock()
	return nil
}

func (h *Host) execArgs() []string {
	return []string{"--addr", strings.TrimPrefix(h.addr, "http://"), "--db", h.db, "--token", h.token}
}

func (h *Host) nodeArgs(extra []string) []string {
	u, _ := url.Parse(h.addr)
	u.User = url.User(h.token)
	args := []string{"agent", "--transport", "web", "--server-url", u.String(),
		"--node-id", h.Agent(), "--node-name", LocalAgent, "--observe", h.observeKinds(), "--timeout", "0"}
	for i := 0; i+1 < len(extra); i++ {
		if extra[i] == "--config" {
			args = append(args, "--config", extra[i+1])
			return args
		}
	}
	return append(args, "--config", h.db+".node.yaml")
}

var otelEndpointEnv = []string{
	"OTEL_EXPORTER_OTLP_ENDPOINT",
	"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
	"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
}

func (h *Host) observeKinds() string {
	for _, key := range otelEndpointEnv {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return "http,tools,commands,processes"
		}
	}
	return "http"
}

func (h *Host) execLaunch() (*process, error) {
	h.mu.Lock()
	env := append([]string(nil), h.cfg.Env...)
	extra := append([]string(nil), h.cfg.Args...)
	hubExtra := append([]string(nil), h.cfg.HubArgs...)
	if len(hubExtra) == 0 {
		hubExtra = extra
	}
	h.mu.Unlock()
	childEnv := h.childEnv(env)
	start := func(bin, name string, args []string) (*exec.Cmd, error) {
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Env = h.cfg.Dir, childEnv
		setProcAttr(cmd)
		cmd.WaitDelay = 10 * time.Second
		cmd.Stdout = &lineWriter{h: h, name: name + "/out"}
		cmd.Stderr = &lineWriter{h: h, name: name + "/err"}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("启动 %s：%w", name, err)
		}
		if err := guardChild(cmd); err != nil {
			h.cfg.Logf("host_event=job_assign_failed name=%s pid=%d err=%v", name, cmd.Process.Pid, err)
		}
		return cmd, nil
	}
	hub, err := start(h.cfg.Bin, "hub", append(h.execArgs(), hubExtra...))
	if err != nil {
		return nil, err
	}
	nodeArgs := h.nodeArgs(extra)
	if nodeArgs[len(nodeArgs)-1] == h.db+".node.yaml" {
		if err := os.WriteFile(h.db+".node.yaml", []byte("{}\n"), 0600); err != nil {
			killGroup(hub)
			_ = hub.Wait()
			return nil, err
		}
	}
	node, err := start(h.cfg.NodeBin, "scan", nodeArgs)
	if err != nil {
		killGroup(hub)
		_ = hub.Wait()
		return nil, err
	}
	done := make(chan struct{})
	var result error
	go func() {
		exits := make(chan error, 2)
		go func() { exits <- hub.Wait() }()
		go func() { exits <- node.Wait() }()
		result = <-exits
		killGroup(node)
		killGroup(hub)
		<-exits
		close(done)
	}()
	return &process{pid: hub.Process.Pid, nodePID: node.Process.Pid,
		done: done,
		wait: func() error { <-done; return result },
		kill: func() { killGroup(node); killGroup(hub) }}, nil
}

func resolveNodeBin(hubBin string) string {
	name := "cyber-scan"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(filepath.Dir(hubBin), name)
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		return path
	}
	path, _ = exec.LookPath(name)
	return path
}

func (h *Host) childEnv(extra []string) []string {
	env := append([]string{}, os.Environ()...)
	for _, prefix := range h.cfg.DropEnvPrefixes {
		if prefix == "" {
			continue
		}
		kept := env[:0]
		for _, kv := range env {
			if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(strings.ToUpper(k), strings.ToUpper(prefix)) {
				continue
			}
			kept = append(kept, kv)
		}
		env = kept
	}
	for _, kv := range extra {
		if k, v, ok := strings.Cut(kv, "="); ok {
			setEnv(&env, k, v)
		}
	}
	if runtime.GOOS != "windows" {
		return env
	}
	path := envValue(env, "PATH")
	if hasExe(path, "ls.exe") {
		return env
	}
	dir := coreutilsDir(path)
	if dir == "" {
		h.cfg.Logf("host: 警告：宿主的 PATH 里没有 ls/grep（agent 的 shell 需要 coreutils）；装 Git for Windows，或把它的 usr\\bin 加进 PATH。否则 agent 会用 cmd 兜底，可能卡住")
		return env
	}
	setEnv(&env, "PATH", dir+string(os.PathListSeparator)+path)
	h.cfg.Logf("host: PATH 里没有 ls，已把 %s 加进宿主 PATH（agent 的 shell 需要 coreutils）", dir)
	return env
}

func coreutilsDir(path string) string {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) || !hasExe(dir, "git.exe") {
			continue
		}
		candidate := filepath.Join(dir, "..", "usr", "bin")
		if hasExe(candidate, "ls.exe") {
			return candidate
		}
	}
	var candidates []string
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "Git", "usr", "bin"))
	}
	if pf := os.Getenv("ProgramFiles(x86)"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "Git", "usr", "bin"))
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		candidates = append(candidates, filepath.Join(la, "Programs", "Git", "usr", "bin"))
	}
	for _, dir := range candidates {
		if st, err := os.Stat(filepath.Join(dir, "ls.exe")); err == nil && !st.IsDir() {
			return dir
		}
	}
	return ""
}

func hasExe(path, name string) bool {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func envValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func setEnv(env *[]string, key, val string) {
	out := make([]string, 0, len(*env)+1)
	for _, kv := range *env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, key) {
			continue
		}
		out = append(out, kv)
	}
	*env = append(out, key+"="+val)
}

type lineWriter struct {
	h    *Host
	name string
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if strings.TrimSpace(line) != "" {
			w.h.tail.add(line)
			w.h.cfg.Logf("host[%s]: %s", w.name, maskToken(line, w.h.token))
		}
	}
	if len(w.buf) > 64<<10 {
		w.buf = w.buf[len(w.buf)-(1<<10):]
	}
	return len(p), nil
}

func (h *Host) waitReady(ctx context.Context) error {
	client := dialHost(h.addr, h.token)
	h.mu.Lock()
	proc := h.cmd
	h.mu.Unlock()
	var processDone <-chan struct{}
	if proc != nil {
		processDone = proc.done
	}
	var last error
	for {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		agents, err := client.Agents(callCtx)
		cancel()
		if err == nil {
			if a, ok := aop.Find(agents, LocalAgent); ok && sameWorkingDir(a.WorkingDir, h.cfg.Dir) && a.ConfigError != "" {
				return &modelNotReady{reason: a.ConfigError}
			}
			if a, ok := readyAgent(agents, h.cfg.RequireProvider); ok {
				if sameWorkingDir(a.WorkingDir, h.cfg.Dir) {
					h.markReady(a)
					return nil
				}
				err = fmt.Errorf("宿主 agent 的工作目录是 %q，不是本实例的 %q（端口可能被另一个实例的宿主占了）",
					a.WorkingDir, h.cfg.Dir)
			} else if h.cfg.RequireProvider {
				err = fmt.Errorf("宿主内置 agent 的 provider/model 未就绪（期望 name=%q 且 WorkingDir/provider/model 均非空；实际 %d 个 agent）",
					LocalAgent, len(agents))
			} else {
				err = fmt.Errorf("宿主没有可用的内置 agent（期望 name=%q 且 WorkingDir 非空；实际 %d 个 agent，是不是用了 --no-agent？）",
					LocalAgent, len(agents))
			}
		}
		last = err
		select {
		case <-processDone:
			return fmt.Errorf("Hub 或 scan 节点在就绪前退出：%s", exitReason(proc.wait()))
		case <-ctx.Done():
			return last
		case <-time.After(readyPoll):
		}
	}
}

type modelNotReady struct{ reason string }

func (e *modelNotReady) Error() string { return "模型不可用：" + e.reason }

func (h *Host) keepModelDegraded(err error) bool {
	var modelErr *modelNotReady
	if !h.cfg.AllowNotReady || !errors.As(err, &modelErr) {
		return false
	}
	message := h.maskSecrets(err.Error())
	h.mu.Lock()
	h.online = true
	h.readyOnce = false
	h.failedReady = 0
	h.lastErr = message
	h.mu.Unlock()
	h.writeRecord()
	h.cfg.Logf("host_event=degraded endpoint=%s last_error=%q（宿主保留终端，模型配置保存后重试）", h.addr, h.maskSecrets(err.Error()))
	return true
}

func (h *Host) diagnostic() string {
	if tail := h.tail.join(); tail != "" {
		return "\n宿主最后输出：\n" + maskToken(tail, h.token)
	}
	return ""
}

func (h *Host) watch(ctx context.Context) {
	defer close(h.stopped)
	floor := h.initialBackoff()
	backoff := floor
	for {
		h.mu.Lock()
		proc := h.cmd
		h.mu.Unlock()
		if proc == nil {
			h.cfg.Logf("host_event=stopped reason=no_process")
			return
		}
		err := proc.wait()
		h.mu.Lock()
		h.running = false
		h.online = false
		h.readyOnce = false
		h.lastErr = "宿主已退出：" + exitReason(err)
		h.mu.Unlock()
		if h.isStopping() {
			h.cfg.Logf("host_event=stopped reason=shutdown")
			return
		}
		if ctx.Err() != nil {
			h.kill()
			h.cfg.Logf("host_event=stopped reason=context")
			return
		}
		h.mu.Lock()
		h.restarts++
		n := h.restarts
		h.mu.Unlock()
		h.cfg.Logf("host_event=restart attempt=%d backoff=%s reason=%q", n, backoff, exitReason(err))
		if !h.sleep(ctx, backoff) {
			h.kill()
			h.cfg.Logf("host_event=stopped reason=context")
			return
		}
		backoff = nextBackoff(backoff, floor)
		for {
			if h.isStopping() || ctx.Err() != nil {
				h.kill()
				h.cfg.Logf("host_event=stopped reason=shutdown")
				return
			}
			if launchErr := h.launch(); launchErr != nil {
				if h.noteReadyFailure(launchErr) {
					h.cfg.Logf("host_event=stopped reason=unhealthy")
					return
				}
				if !h.sleep(ctx, backoff) {
					h.cfg.Logf("host_event=stopped reason=context")
					return
				}
				backoff = nextBackoff(backoff, floor)
				continue
			}
			readyCtx, cancel := context.WithTimeout(ctx, h.readyTimeout())
			readyErr := h.waitReady(readyCtx)
			cancel()
			if readyErr == nil || h.keepModelDegraded(readyErr) {
				backoff = floor
				break
			}
			h.kill()
			h.reap()
			if h.noteReadyFailure(readyErr) {
				h.cfg.Logf("host_event=stopped reason=unhealthy")
				return
			}
			if !h.sleep(ctx, backoff) {
				h.cfg.Logf("host_event=stopped reason=context")
				return
			}
			backoff = nextBackoff(backoff, floor)
		}
	}
}

func exitReason(err error) string {
	if err == nil {
		return "clean exit"
	}
	return err.Error()
}

func (h *Host) kill() {
	h.mu.Lock()
	proc := h.cmd
	h.mu.Unlock()
	if proc != nil {
		proc.kill()
	}
}

func (h *Host) reap() {
	h.mu.Lock()
	proc := h.cmd
	h.mu.Unlock()
	if proc != nil && proc.wait != nil {
		_ = proc.wait()
	}
	h.mu.Lock()
	h.running = false
	h.online = false
	h.readyOnce = false
	h.mu.Unlock()
}

func (h *Host) maskSecrets(s string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s = maskToken(s, h.token)
	for _, kv := range h.cfg.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && v != "" && (strings.Contains(strings.ToUpper(k), "KEY") || strings.Contains(strings.ToUpper(k), "TOKEN")) {
			s = strings.ReplaceAll(s, v, "<secret>")
		}
	}
	return s
}

func pickAddr(preferred string) (string, error) {
	if p := strings.TrimSpace(preferred); p != "" {
		if ln, err := net.Listen("tcp", p); err == nil {
			addr := ln.Addr().String()
			_ = ln.Close()
			return addr, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("本地宿主没有可用端口：%w", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

func maskToken(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "<token>")
}

type tailBuffer struct {
	mu    sync.Mutex
	max   int
	lines []string
}

func (t *tailBuffer) add(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
}

func (t *tailBuffer) join() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}
