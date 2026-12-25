package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/bundle"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/kb"
	"github.com/kksty/saker/internal/modelclient"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/pocs"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/settings"
	"github.com/kksty/saker/internal/skills"
)

var buildVersion = "dev"

func main() {
	if maybeRunCLI(os.Args[1:]) {
		return
	}
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	agentAPIBase := flag.String("agent-api-base", "", "scan 节点可达的控制面 URL；多机部署时显式设置，默认由 --addr 推导")
	dataDir := flag.String("data", "./data", "instance root: projects, tools, templates")
	projectID := flag.String("project", "", "打开哪个项目（默认第一个）")
	harnessBin := flag.String("harness", "", "cyber-harness Hub 路径（默认 saker 同目录及 PATH）")
	scanBin := flag.String("scan", "", "cyber-scan 节点路径（默认 Hub 同目录及 PATH）")
	hostAddr := flag.String("host-addr", "127.0.0.1:18766", "本机 cyber-harness Hub的监听地址（被占用时自动换一个空闲端口）")
	requireHostReady := flag.Bool("require-host-ready", false,
		"本机宿主没就绪就退出；默认降级启动控制台（API/设置可用，不派发），在「设置 → 模型」修好后宿主自动重启")
	timeout := flag.Duration("timeout", 0, "per-run timeout, 0 means none")
	idleTimeout := flag.Duration("idle-timeout", 30*time.Minute, "cancel a run with no events for this long (0 disables)")
	maxEvidence := flag.Int("max-evidence", 200, "每次 run 最多自动登记的证据文件数（交接口声明的证据不受此限）")
	scope := flag.String("scope", "", "authorised scope for new projects, injected into every dispatch brief")

	noDecider := flag.Bool("no-decider", false, "ledger and dispatch only; do not start the deciders")
	modelName := flag.String("model", "", "model name (default CYBER_MODEL)")
	modelURL := flag.String("model-url", "", "OpenAI-compatible endpoint (default CYBER_BASE_URL)")
	modelKey := flag.String("model-key", "", "API key (default CYBER_API_KEY)")
	maxRuns := flag.Int("max-runs", 3, "default max concurrent intent runs per project (recommended minimum 3; 0 = uncapped); a project can override it in 设置 → 项目并发")
	maxWorkers := flag.Int("max-workers", 0, "实例级并发上限：所有项目同时在跑的意图 run 数（0=不限）；purpose run 不计")
	debounce := flag.Duration("debounce", 3*time.Second, "wake-up debounce window")
	heartbeat := flag.Duration("heartbeat", 5*time.Minute, "idle heartbeat interval")
	roundTimeout := flag.Duration("round-timeout", 15*time.Minute,
		"指挥官单轮墙钟上限：超时按 canceled 截断，下一次唤醒重新决策（0 = 不限）")
	extraSkills := flag.String("skills", "", "额外的 harness skills，逗号分隔（名字或 SKILL.md 路径）")
	consoleToken := flag.String("console-token", "", "控制台登录令牌（默认读 SAKER_CONSOLE_TOKEN；都不给就自动生成 <data>/console.token）")
	consoleTokenFile := flag.String("console-token-file", "", "从文件读控制台令牌（避免出现在命令行/进程列表里）")
	harnessConfig := flag.String("harness-config", "", "harness 用户配置（默认 ~/.cyber/cyber.yaml）；控制台「设置」直接读写它")
	showVersion := flag.Bool("version", false, "打印版本后退出")
	flag.Parse()
	if guardBareInvocation(os.Args, flag.Usage, os.Exit) {
		return
	}
	if flag.NArg() > 0 {
		log.Fatalf("无法识别的参数：%v（--scope 等含空格的值要加引号，否则后面的 flag 会被静默忽略）", flag.Args())
	}

	if *showVersion {
		fmt.Println("saker", buildVersion)
		return
	}

	data := absPath(*dataDir)
	if err := os.MkdirAll(data, 0o755); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	listener, err := listenConsole(*addr)
	if err != nil {
		log.Fatalf("控制台地址 %s 已被占用（可能已有一个 saker 实例在跑）：%v；先停掉旧实例再启动", *addr, err)
	}
	if err := bundle.CleanTransferRoot(data); err != nil {
		log.Printf("project: 清理导入暂存失败（不影响启动）：%v", err)
	}

	bin := *harnessBin
	if bin == "" {
		bin = executor.ResolveBin("cyber-harness")
	} else {
		bin = executor.NormalizePath(bin)
	}
	if abs, err := filepath.Abs(bin); err == nil && bin != "" {
		bin = abs
	}
	nodeBin := *scanBin
	if nodeBin != "" {
		nodeBin = absPath(executor.NormalizePath(nodeBin))
	}
	log.Printf("harness Hub: %s", bin)

	nodePath := filepath.Join(data, "nodes.json")
	var extra node.File
	if st, statErr := os.Stat(nodePath); statErr == nil && !st.IsDir() {
		f, err := node.Read(nodePath)
		if err != nil {
			log.Fatalf("节点清单: %v", err)
		}
		extra = f
	} else if statErr != nil && !os.IsNotExist(statErr) {
		log.Fatalf("节点清单 %s: %v", nodePath, statErr)
	}
	if bin == "" {
		log.Fatalf("找不到 cyber-harness：用 --harness 指定，或放到 saker 同目录 / PATH；同时需要 cyber-scan")
	}

	mgr, err := loadProjects(filepath.Join(data, "projects"), *projectID)
	if err != nil {
		log.Fatalf("%v", err)
	}

	skillDir, err := prepareSkills(data)
	if err != nil {
		log.Fatalf("%v", err)
	}
	log.Printf("skills: commander/collaborate · %s", filepath.Join(data, ".cyber", "skills"))
	resolved, err := skills.Resolve(strings.Split(*extraSkills, ","), skillDir)
	if err != nil {
		log.Fatalf("skills: %v", err)
	}
	if len(resolved) > 0 {
		log.Printf("skills: %d 个 · %s", len(resolved), strings.Join(resolved, ", "))
	}

	kbDir := filepath.Join(data, "kb")
	builtin, err := kb.Ensure(kbDir)
	if err != nil {
		log.Printf("kb: %v", err)
	}
	kbLib, err := kb.Open(kbDir)
	if err != nil {
		log.Printf("kb: %v", err)
	} else if n := len(kbLib.Entries()); n > 0 {
		if local := n - builtin; local > 0 {
			log.Printf("kb: %d 条（内置 %d + 现场 %d）· %s", n, builtin, local, kbDir)
		} else {
			log.Printf("kb: %d 条 · %s", n, kbDir)
		}
	}

	lib := pocs.New(filepath.Join(data, "pocs"))

	vulns, vulnQuarantine, err := openVulnLibrary(filepath.Join(data, "vulns"))
	if err != nil {
		log.Fatalf("open vuln library: %v", err)
	}

	if *harnessConfig != "" {
		_ = os.Setenv("SAKER_HARNESS_CONFIG", absPath(*harnessConfig))
	}
	st, err := settings.Load(filepath.Join(data, "settings.json"))
	if err != nil {
		log.Fatalf("settings: %v", err)
	}
	if *modelURL != "" {
		_ = os.Setenv(modelclient.EnvBase, *modelURL)
	}
	if *modelKey != "" {
		_ = os.Setenv(modelclient.EnvKey, *modelKey)
	}
	if *modelName != "" {
		_ = os.Setenv(modelclient.EnvModel, *modelName)
	}
	eff := st.Effective()
	hubHarnessArgs, harnessArgs, err := runtimeHarnessArgs(st, data)
	if err != nil {
		log.Fatalf("准备宿主运行配置：%v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	token, tokenPath, generated, err := ensureConsoleToken(data, *consoleToken, *consoleTokenFile)
	if err != nil {
		log.Fatalf("控制台令牌：%v", err)
	}
	if generated {
		log.Print(consoleTokenNotice(tokenPath))
	}
	sessionEnv, envErr := writeSessionEnv(data)
	if envErr != nil {
		log.Printf("会话环境脚本写入失败（模型需手动读 .saker/auth）：%v", envErr)
		sessionEnv = ""
	}

	var localHost *host.Host
	specs := make([]node.Spec, 0, len(extra.Nodes)+1)
	lastHost, hadHost, recErr := host.ReadRecord(data)
	if recErr != nil {
		log.Printf("host: 上次宿主记录不可用：%v", recErr)
	}
	if hadHost {
		log.Printf("host: 上次宿主 endpoint=%s pid=%d started_at=%s restarts=%d（记录仍在，说明上次没有正常退出）",
			lastHost.Endpoint, lastHost.PID, lastHost.StartedAt.Format(time.RFC3339), lastHost.Restarts)
	}
	orphans, sweepErr := host.SweepOrphans(ctx, data, log.Printf)
	switch {
	case sweepErr != nil:
		log.Printf("host: 清理陈旧宿主失败（不影响启动）：%v", sweepErr)
	case orphans.DryRun:
		log.Printf("host: 陈旧宿主 dry-run：候选 %d，未回收（SAKER_HOST_CLEANUP=dry）", orphans.Candidates)
	case orphans.Candidates > 0:
		log.Printf("host: 陈旧宿主：候选 %d，回收 %d，失败 %d", orphans.Candidates, orphans.Reaped, orphans.Failed)
	}
	localHost, err = host.Start(ctx, host.Config{
		Bin:             bin,
		NodeBin:         nodeBin,
		Dir:             data,
		Addr:            *hostAddr,
		Token:           hubAccessToken(token, data),
		Env:             hostEnv(eff.Env(), sessionEnv),
		DropEnvPrefixes: []string{"SAKER_CONSOLE_TOKEN"},
		Args:            harnessArgs,
		HubArgs:         hubHarnessArgs,
		Persist:         true,
		RequireProvider: eff.Configured(),
		AllowNotReady:   !*requireHostReady,
		Logf:            log.Printf,
	})
	if err != nil {
		switch {
		case startInterrupted(ctx, err):
			log.Printf("启动在宿主就绪前被终止信号中断，退出")
			return
		case errors.Is(err, host.ErrNotReady) && localHost != nil:
			log.Printf("WARNING: %v", err)
			log.Printf("WARNING: 控制台以降级模式继续启动：可以查看账本、在「设置 → 模型」修好连接；保存后宿主会自动重启，就绪前不会派发新 run（--require-host-ready 可改回直接退出）")
		default:
			log.Fatalf("本机宿主: %v", err)
		}
	}
	swept, sweepErr := host.SweepStaleSessions(ctx, data, localHost.Endpoint(), log.Printf, localHost.Agent())
	if sweepErr != nil {
		log.Printf("host: 清理陈旧会话指针失败（不影响启动）：%v", sweepErr)
	} else if swept.Cleaned > 0 || swept.Failed > 0 {
		log.Printf("host: 会话指针清理：改名 %d，保留 %d，失败 %d", swept.Cleaned, swept.Kept, swept.Failed)
	}
	sweptFor := strings.TrimRight(localHost.Endpoint(), "/")
	localHost.AddOnReady(func(aop.Agent) {
		ep := strings.TrimRight(localHost.Endpoint(), "/")
		if strings.EqualFold(ep, sweptFor) {
			return
		}
		sweptFor = ep
		s, err := host.SweepStaleSessions(ctx, data, ep, log.Printf, localHost.Agent())
		if err != nil {
			log.Printf("host: endpoint 变更，会话指针清理失败（不影响运行）：%v", err)
		} else if s.Cleaned > 0 {
			log.Printf("host: endpoint 变更，会话指针清理：改名 %d", s.Cleaned)
		}
	})
	if isPlaintextRemote(localHost.Endpoint()) {
		log.Printf("警告：本机宿主监听在 %s（非 loopback）：它的 token 等于这台机器的 shell，只应放在可信网段", localHost.Endpoint())
	}
	specs = append(specs, node.Spec{
		ID:    "local",
		AOP:   localHost.Endpoint(),
		Token: localHost.Token(),
		Agent: localHost.Agent(),
		Note:  "本机宿主（控制台启动的 Hub + scan 节点）",
	})
	specs = append(specs, extra.Nodes...)
	var observer *ioa.Observer
	if localHost != nil {
		client := ioa.New(localHost.Endpoint(), localHost.Token(), localHost.Agent())
		if o, err := ioa.NewObserver(client, filepath.Join(data, "ioa")); err != nil {
			log.Printf("ioa observer: %v", err)
		} else {
			observer = o
		}
	}
	nodes, err := node.New(specs, extra.Default)
	if err != nil {
		log.Fatalf("节点清单: %v", err)
	}
	if len(extra.Nodes) == 0 {
		log.Printf("nodes: 本机 Hub；自动发现注册的 scan 节点")
	} else {
		log.Printf("nodes: 本机宿主 + %d 个配置节点", len(extra.Nodes))
	}
	for _, n := range nodes.Infos() {
		mark := ""
		if n.Default {
			mark = "（默认）"
		}
		note := ""
		if n.Note != "" {
			note = " · " + n.Note
		}
		if n.Transport == "aop" {
			note += " · AOP " + n.Endpoint
		}
		log.Printf("  node %s%s%s", n.ID, note, mark)
	}
	if missing := nodes.Missing(); len(missing) > 0 {
		log.Printf("WARNING: 审计节点找不到可执行文件：%s", strings.Join(missing, "；"))
	}
	warnExposure(*addr, nodes)
	nodes.SetLLM(eff.Env(), eff.AuditArgs())
	var h *hub
	nodes.SetLocalID("local")
	discoveryCtx, discoveryCancel := context.WithTimeout(ctx, 3*time.Second)
	if err := nodes.RefreshNodes(discoveryCtx); err != nil {
		log.Printf("nodes: 发现 scan 节点失败：%v", err)
	}
	discoveryCancel()

	cfg := hubConfig{
		DataDir:        data,
		Nodes:          nodes,
		LocalHost:      localHost,
		IOA:            observer,
		APIBase:        resolvedAPIBase(*addr, *agentAPIBase),
		ConsoleToken:   token,
		SessionEnv:     sessionEnv,
		Collab:         collab.NewRegistry(24 * time.Hour),
		Timeout:        *timeout,
		IdleTimeout:    *idleTimeout,
		MaxEvidence:    *maxEvidence,
		Scope:          *scope,
		Skills:         resolved,
		SkillsDir:      skillDir,
		KB:             kbLib,
		KBDir:          kbDir,
		MaxRuns:        *maxRuns,
		MaxWorkers:     *maxWorkers,
		Debounce:       *debounce,
		Heartbeat:      *heartbeat,
		RoundTimeout:   *roundTimeout,
		NoDecider:      *noDecider,
		DefaultProject: *projectID,
	}
	if cfg.Timeout <= 0 {
		log.Printf("WARNING: 未配置 --timeout：单 run 无硬超时，超时收尾窗口不会生效（中断前不会提示模型写证据）；需要时设置 --timeout（单意图 60m、深链 90m）")
	}
	h = newHub(ctx, cfg, mgr, st, lib, vulns)
	h.vulnQuarantine = vulnQuarantine
	h.start()
	if observer != nil {
		observer.OnRecord = h.onNativeIOA
		go observer.Run(ctx, 5*time.Second, func(err error) { log.Printf("ioa observer: %v", err) })
	}
	if localHost != nil {
		localHost.AddOnReady(func(aop.Agent) { h.wakeAll("host_ready") })
	}

	for _, p := range mgr.All() {
		log.Printf("project: %s（%s）", p.ID, p.Name)
	}
	if eff.Configured() && !*noDecider {
		log.Printf("decision: model=%s", eff.Model)
	} else if !*noDecider {
		log.Printf("decision: 未配置模型（控制台「设置」里配，或设 CYBER_*）")
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           withBodyLimit(withSecurityHeaders(withConsoleAuth(h, token, cfg.Collab))),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		stop()
		shutdownConsole(httpSrv, shutdownCleanupGrace, func() {
			deadline := time.Now().Add(shutdownCleanupGrace)
			var waits sync.WaitGroup
			drainBudget := time.Until(deadline) - hostStopBudget
			if drainBudget <= 0 {
				drainBudget = time.Second
			}
			if drainBudget > shutdownDrainTimeout {
				drainBudget = shutdownDrainTimeout
			}
			if n := h.DrainAll(drainBudget); n > 0 {
				log.Printf("shutdown: 收尾取消 %d 个运行", n)
			}
			if localHost != nil {
				log.Printf("shutdown: 停止本机宿主")
				waits.Add(1)
				go func() {
					defer waits.Done()
					if !localHost.StopWithin(hostStopBudget) {
						log.Printf("shutdown: 本机宿主在 %s 内未退出，已强杀并继续退出", hostStopBudget)
					}
				}()
			}

			waits.Wait()
		})
	}()

	log.Printf("Saker listening on http://%s", *addr)
	log.Printf("  data=%s", data)
	log.Printf("  控制台 http://%s/ （%d 个项目）", *addr, mgr.Len())
	if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve: %v", err)
	}
	<-shutdownDone
}

func consoleTokenNotice(path string) string {
	return fmt.Sprintf("已生成控制台令牌并写入 %s（不在日志打印；查看：cat %s）", path, path)
}

func listenConsole(addr string) (net.Listener, error) {
	return net.Listen("tcp", addr)
}

func projectIDs(m *project.Manager) string {
	all := m.All()
	out := make([]string, 0, len(all))
	for _, p := range all {
		out = append(out, p.ID)
	}
	return strings.Join(out, ", ")
}

func loadProjects(root, requestedID string) (*project.Manager, error) {
	mgr, err := project.OpenPooled(root)
	if err != nil {
		return nil, fmt.Errorf("open projects: %w", err)
	}
	if skipped := mgr.Skipped(); len(skipped) > 0 {
		ids := make([]string, 0, len(skipped))
		for _, s := range skipped {
			ids = append(ids, s.ID)
		}
		log.Printf("实例降级启动：%d 个项目没加载（%s），其它项目照常；控制台的 /api/projects 会带 skipped_projects", len(skipped), strings.Join(ids, ", "))
	}
	if mgr.Len() == 0 && len(mgr.Skipped()) == 0 {
		log.Printf("实例没有任何项目（%s 为空）：/api/projects 返回空列表，从控制台新建第一个项目", root)
	}
	if requestedID == "" {
		return mgr, nil
	}
	if p := mgr.Get(requestedID); p != nil {
		return mgr, nil
	}
	if sk, ok := mgr.SkippedProject(requestedID); ok {
		return nil, fmt.Errorf("项目 %s 没能加载：%s（目录 %s）；修好或移走该目录后重启，其它项目可以照常启动", sk.ID, sk.Err, sk.Dir)
	}
	return nil, fmt.Errorf("没有这个项目：%s（现有：%s）", requestedID, projectIDs(mgr))
}

func resolvedAPIBase(addr, public string) string {
	if strings.TrimSpace(public) != "" {
		return strings.TrimRight(strings.TrimSpace(public), "/")
	}
	return apiBase(addr)
}

func apiBase(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func startInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}
