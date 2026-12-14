package main

// docs/03 §4.7 长链路验收：真实 harness 下的端到端脚本。
//
// 被测链路（不是夹具模拟）：
//
//	执行者 run（真实 cyber-harness 会话）
//	  → bash 里 POST $SAKER_AGENT/declarations 声明事实（账本真值）
//	  → bash 里 POST $SAKER_AGENT/messages 给 commander
//	  → hub.PostMessage 在发送时写 IOA（指挥官没有活跃轮次时用
//	    saker:commander:<projectID> 哨兵）
//	  → hub 的 IOA observer 观察到记录，记 native_request 并 Wake 决策器
//	  → 指挥官下一轮从 native inbox 读到消息正文与 fact id
//
// 后面三条用例分别覆盖指挥官拿到消息后的 continue / steer / 新意图三条路。
// 全部用 SAKER_HARNESS_BIN / SAKER_SCAN_BIN 开关；没有二进制时 t.Skip。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/skills"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/vulnlib"
)

// e2eObserverInterval 是生产装配的轮询间隔：cmd/saker/main.go 对本地宿主
// observer.Run(ctx, 5*time.Second, ...)。它是 4.7「去抖窗口」之外的另一半
// 可观察延迟：消息先写进 IOA，observer 下一次 Step 才看到它并 Wake。
const e2eObserverInterval = 5 * time.Second

// e2eDebounce 是测试缩短后的 decider.Runner.Debounce（生产默认 3s）。
// Wake(reason) 只是把一轮排进 decider 的 debounce 窗口，窗口走完才调
// 指挥官；所以从消息被 observer 看到到指挥官开始跑，最多一个 Debounce。
const e2eDebounce = time.Second

// e2eNativeHeader 是 native inbox 段落的固定标题（internal/api/native_inbox.go）。
const e2eNativeHeader = "## 未读消息（IOA）"

const e2eHarnessSkip = "set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the real long-chain acceptance"

// e2eModelCall 是一次 provider 请求里测试关心的部分。
type e2eModelCall struct {
	at         time.Time
	stream     bool
	lastUser   string
	toolResult string
	// allText 是整段请求里所有消息正文的拼接。「新会话只有任务书和挂载事实」
	// 这类断言要证明旧会话的内容没有随上下文带过来，而 lastUser 只看本轮。
	allText string
}

// e2eGateway 是本地假模型网关：它只决定模型说什么（一条 bash 命令或一句
// 文本），harness、工具子进程、Saker mux、IOA、账本都是真的。
type e2eGateway struct {
	mu     sync.Mutex
	calls  []e2eModelCall
	onCall func(call e2eModelCall) e2eReply
}

// e2eReply 二选一：command 非空时回一个 bash 工具调用，否则回一段文本。
// wait 非 nil 时先挂住这次模型请求（用来把 run 保持在「运行中」），直到测试
// 放行或宿主取消请求。
type e2eReply struct {
	callID   string
	command  string
	toolName string
	toolArgs string
	text     string
	wait     <-chan struct{}
}

func (g *e2eGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := e2eReadModelCall(r)
	g.mu.Lock()
	g.calls = append(g.calls, call)
	g.mu.Unlock()
	reply := e2eReply{text: "ok"}
	if g.onCall != nil {
		reply = g.onCall(call)
	}
	if reply.wait != nil {
		select {
		case <-reply.wait:
		case <-r.Context().Done():
			return
		}
	}
	if reply.command != "" {
		e2eWriteToolCall(w, call.stream, reply.callID, "bash",
			`{"command":`+e2eJSONString(reply.command)+`}`)
		return
	}
	if reply.toolName != "" {
		args := reply.toolArgs
		if args == "" {
			args = "{}"
		}
		e2eWriteToolCall(w, call.stream, reply.callID, reply.toolName, args)
		return
	}
	if reply.text == "" {
		reply.text = "ok"
	}
	e2eWriteText(w, call.stream, reply.text)
}

func (g *e2eGateway) snapshot() []e2eModelCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]e2eModelCall(nil), g.calls...)
}

// e2eReadModelCall 提取最后一个非空 user 文本和最后一个 tool 结果。harness
// 把会话历史整段带上，所以「最后一条」才是本轮输入；旧结果只是历史。
func e2eReadModelCall(r *http.Request) e2eModelCall {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	call := e2eModelCall{at: time.Now(), stream: req.Stream}
	for _, message := range req.Messages {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(message, &m) != nil {
			continue
		}
		text := e2eContentText(m.Content)
		call.allText += text + "\n"
		switch m.Role {
		case "tool":
			call.toolResult = text
		case "user":
			if strings.TrimSpace(text) != "" {
				call.lastUser = text
			}
		}
	}
	return call
}

func e2eContentText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(part.Text)
	}
	return b.String()
}

func e2eJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func e2eWriteToolCall(w http.ResponseWriter, stream bool, callID, name, arguments string) {
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"fixture","object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":%q,"type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25}}`,
			callID, name, e2eJSONString(arguments))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":%q,\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%s}}]},\"finish_reason\":null}]}\n\n",
		callID, name, e2eJSONString(arguments))
	_, _ = w.Write([]byte("data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"))
	_, _ = w.Write([]byte("data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture-model\",\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":5,\"total_tokens\":25}}\n\n"))
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

func e2eWriteText(w http.ResponseWriter, stream bool, text string) {
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"fixture","object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":2,"total_tokens":22}}`, text)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", text)
	_, _ = w.Write([]byte("data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":2,\"total_tokens\":22}}\n\n"))
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

// e2eEnv 是一个隔离实例：真实 harness + 真项目 + 真 hub（含 IOA observer 与
// decider）+ 本地假模型网关。
type e2eEnv struct {
	t       *testing.T
	ctx     context.Context
	p       *project.Project
	h       *hub
	k       *kit
	gateway *e2eGateway
}

func newE2EEnv(t *testing.T, onCall func(call e2eModelCall) e2eReply) *e2eEnv {
	t.Helper()
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip(e2eHarnessSkip)
	}
	// attach 会启动 watcher/observer 协程；t.TempDir 的“清理时必须为空”会成为
	// 偶发失败，所以像 createOptionsHub 一样 best-effort 删除。
	root, err := os.MkdirTemp("", "saker-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	p, err := mgr.Create("长链路验收", "")
	if err != nil {
		t.Fatal(err)
	}
	gateway := &e2eGateway{onCall: onCall}
	modelSrv := httptest.NewServer(gateway)

	// commander 技能由 harness 自己 /skill:commander 展开；不安装它，真实
	// harness 的指挥官轮会在展开阶段失败，测的就不是 4.7 的链路。
	if _, err := skills.Install(skills.Commander, filepath.Join(root, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "fixture.yaml")
	configBody := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(configBody), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	harness, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: root, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		cancel()
		modelSrv.Close()
		_ = os.RemoveAll(root)
		t.Fatalf("start real harness: %v", err)
	}
	registry, err := node.New([]node.Spec{{ID: "local", AOP: harness.Endpoint(), Token: harness.Token(), Agent: harness.Agent()}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	// node.New's second argument is the default node; the local-node id (what
	// attach/dispatch use for readiness and placement) is set explicitly, like
	// cmd/saker's boot path does.
	registry.SetLocalID("local")
	observer, err := ioa.NewObserver(ioa.New(harness.Endpoint(), harness.Token(), harness.Agent()), filepath.Join(root, "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := vulnlib.Open(filepath.Join(root, "vulns"))
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{
		cfg: hubConfig{
			DataDir:   root,
			Nodes:     registry,
			IOA:       observer,
			Collab:    collab.NewRegistry(time.Hour),
			Debounce:  e2eDebounce,
			Heartbeat: time.Hour,
			Timeout:   2 * time.Minute,
		},
		mgr:           mgr,
		ctx:           ctx,
		vulns:         lib,
		kits:          map[string]*kit{},
		ioaClients:    map[string]*ioa.Client{},
		auxiliaryGate: executor.NewGate(1),
	}
	k := h.attach(p)
	k.srv.LocalHostStatus = harness.Status
	k.dec.SetModelName("fixture-model")

	console := httptest.NewServer(h)
	k.srv.APIBase = console.URL
	h.cfg.APIBase = console.URL
	// 只把观察回调接上再启动轮询：先起 observer 会让它把启动前的历史记录当成
	// 新的调度需求（Observer 用 startedAt 区分，但这里没有更早的记录）。
	observer.OnRecord = h.onNativeIOA
	go observer.Run(ctx, e2eObserverInterval, func(err error) { t.Logf("ioa observer: %v", err) })

	env := &e2eEnv{t: t, ctx: ctx, p: p, h: h, k: k, gateway: gateway}
	t.Cleanup(func() {
		cancel()
		console.Close()
		harness.Stop()
		k.srv.BeginShutdown()
		k.srv.WaitIdle(2 * time.Second)
		_ = p.Store.Close()
		modelSrv.Close()
		_ = os.RemoveAll(root)
	})
	return env
}

// callConsole 走真实的 hub 路由：/p/<project>/api/...。测试实例没有控制台
// 令牌门（那不是 4.7 的被测对象），项目 mux 与 handler 都是生产代码。
func (e *e2eEnv) callConsole(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/p/"+e.p.ID+"/api"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// callAgent 以给定身份走真实 /agent/<project>/api 面（参与者 curl 的入口）。
func (e *e2eEnv) callAgent(ident collab.Identity, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/agent/"+e.p.ID+"/api"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ident.Token)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// ensureCommanderSession runs one real commander round so the project has a
// commander session marker. 4.7 的场景本身是「指挥官派活后执行者跑」，因此
// 消息写给哨兵时指挥官一定有历史会话；这也让 sentinel→commander 的投影有
// participant 映射（projectParticipants 只从会话标记/run 行建立映射）。
func (e *e2eEnv) ensureCommanderSession() {
	e.t.Helper()
	d := e.k.dec.Run(e.ctx, "e2e_boot", true)
	if d == nil {
		e.t.Fatalf("commander boot round did not run: status=%+v host=%v", e.k.dec.Status(), e.k.srv.CheckCommanderHost())
	}
	if d.Error != "" {
		e.t.Fatalf("commander boot round: %s", d.Error)
	}
}

func e2eWaitRun(t *testing.T, p *project.Project, runID string, timeout time.Duration) model.Run {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if run, ok := p.Store.GetRun(runID); ok && run.Status != model.RunRunning {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %s did not settle in %s", runID, timeout)
	return model.Run{}
}

func e2eWaitCondition(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// e2eCommanderRuns returns this project's commander run rows in ledger order.
func e2eCommanderRuns(p *project.Project) []model.Run {
	out := make([]model.Run, 0)
	for _, run := range p.Store.Runs() {
		if run.Purpose == "commander" {
			out = append(out, run)
		}
	}
	return out
}

// liveFactScript 是执行者在一次运行里真正执行的工具脚本：先声明事实，等模型
// 看到结果后再给指挥官发一条带 fact id 的消息。拆成两个 bash 调用是为了让
// 「只入账」与「发消息」之间留下可观察的时间窗——4.7 的原口径正是「入账本身
// 不唤醒指挥官，是那条消息唤醒」。
type liveFactScript struct {
	mu            sync.Mutex
	declaredAt    time.Time
	sentAt        time.Time
	readAt        time.Time
	readPrompt    string
	declareIssued bool
	reportIssued  bool
	sentSeen      bool
	// reportGate 让测试在「事实已入账」与「给指挥官发消息」之间留一段可任意
	// 延长的安静窗口：4.7 要证明的是这段窗口里指挥官不会自己动，而不是靠
	// 两个纳秒级时间戳的先后。
	reportGate <-chan struct{}
	// release 让执行者在发完消息后继续「运行中」，直到测试做完断言；这样
	// run 结束产生的 unowned_result 不会冒充 native_request 去买指挥官一轮。
	release <-chan struct{}
}

const e2eLiveWorkerMarker = "E2E-LIVE-WORKER"

const e2eDeclareScript = `set -u
body=$(printf '{"session_id":"%s","turn_id":"%s","call_id":"%s","declaration_id":"e2e-live","kind":"note","title":"运行中入账","summary":"执行者在运行中声明的事实"}' \
  "$CYBER_INVOCATION_SESSION" "$CYBER_INVOCATION_TURN" "$CYBER_INVOCATION_CALL")
curl -sS -X POST -H "$SAKER_AUTH" -H 'Content-Type: application/json' --data "$body" "$SAKER_AGENT/declarations" > e2e-decl.json
echo '@@DECL-BEGIN'
cat e2e-decl.json
echo
echo '@@DECL-END'
grep -o 'f_[a-z0-9]*' e2e-decl.json | head -n 1 > e2e-fact-id.txt
printf '@@FACT=%s\n' "$(cat e2e-fact-id.txt)"
`

const e2eReportScript = `set -u
fid=$(cat e2e-fact-id.txt)
body=$(printf '{"to":"commander","kind":"say","text":"运行中入账事实 fact=%s 已写入账本","fact_refs":["%s"],"idempotency_key":"e2e-live-report-1"}' "$fid" "$fid")
curl -sS -X POST -H "$SAKER_AUTH" -H 'Content-Type: application/json' --data "$body" "$SAKER_AGENT/messages"
echo
echo '@@E2E-SENT'
`

func (s *liveFactScript) onCall(call e2eModelCall) e2eReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(call.lastUser, e2eLiveWorkerMarker) && strings.Contains(call.toolResult, "@@DECL-END") && !s.reportIssued:
		// 第一次看到声明结果：记录「事实已入账」的时刻；发消息的工具调用等
		// 测试放行，好让「只入账」的窗口可以被观察。
		s.declaredAt = call.at
		s.reportIssued = true
		return e2eReply{callID: "e2e-call-report", command: e2eReportScript, wait: s.reportGate}
	case strings.Contains(call.lastUser, e2eLiveWorkerMarker) && strings.Contains(call.toolResult, "@@E2E-SENT") && !s.sentSeen:
		// 消息 POST 已完成（工具输出里有 @@E2E-SENT），此后才会被 observer 看到。
		s.sentAt = call.at
		s.sentSeen = true
		// 不结束这一轮：让「运行中」成立，直到断言完成（或宿主取消请求）。
		return e2eReply{text: "worker done", wait: s.release}
	case strings.Contains(call.lastUser, e2eLiveWorkerMarker) && !s.declareIssued:
		s.declareIssued = true
		return e2eReply{callID: "e2e-call-declare", command: e2eDeclareScript}
	case strings.Contains(call.lastUser, e2eNativeHeader):
		if s.readAt.IsZero() {
			s.readAt = call.at
			s.readPrompt = call.lastUser
		}
		return e2eReply{text: "commander read"}
	default:
		return e2eReply{text: "ok"}
	}
}

// 真实 harness 下「运行中入账 → 一次去抖窗口内到达指挥官」。
//
// 可观察上界来自实现本身：
//   - 消息由 PostMessage 在发送时写进 IOA（hub.postMessage）；
//   - hub 的 observer 每 5s 轮询一次（cmd/saker/main.go），看到记录后
//     NoteCommanderNativeMailAt（写 native_request）并 dec.Wake("message")；
//   - decider.Runner 的 Wake 只排队，debounce 窗口（生产 3s，本测试 1s）走完
//     才调指挥官；之后才是启动 harness 会话/拼提示词的开销。
//
// 因此这里断言「消息发送可见」到「指挥官模型请求到达」≤ observer 间隔 +
// debounce + 3s 余量；这不是一个碰巧够大的 sleep，而是三个实现常量的和。
//
// 账本消息行正在退役（4.4 步骤 6）：这里不读 Store.Messages，只认 IOA 投影里
// 的那一条记录；消息身份也按 nativeMessageIdentity 的规则取 envelope id，
// 回退 IOA transport id。
func TestHarnessLiveFactDeclarationReachesCommanderWithinDebounceWindow(t *testing.T) {
	release := make(chan struct{})
	reportGate := make(chan struct{})
	t.Cleanup(func() { close(release) })
	script := &liveFactScript{release: release, reportGate: reportGate}
	env := newE2EEnv(t, script.onCall)
	env.ensureCommanderSession()

	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       e2eLiveWorkerMarker + " 运行中入账",
		Description: "执行者在运行中声明事实并发给指挥官",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	// 声明完成即写入账本；执行者此时仍在运行（脚本在发完消息后挂住本轮）。
	e2eWaitCondition(t, 60*time.Second, "the executor's in-run declaration", func() bool {
		_, ok := env.p.Store.FindDeclaration(in.ID, "", "e2e-live")
		return ok
	})
	fact, ok := env.p.Store.FindDeclaration(in.ID, "", "e2e-live")
	if !ok {
		t.Fatal("the executor's in-run declaration is missing from the ledger")
	}
	if fact.Title != "运行中入账" {
		t.Fatalf("declared fact = %+v", fact)
	}
	run, ok := env.p.Store.GetRun(runID)
	if !ok || run.Status != model.RunRunning {
		t.Fatalf("executor run is not running while the fact is being reported: %+v", run)
	}
	e2eWaitCondition(t, 10*time.Second, "the declaration tool result at the gateway", func() bool {
		script.mu.Lock()
		defer script.mu.Unlock()
		return !script.declaredAt.IsZero()
	})
	// 安静窗口：事实已经入账，消息还没发出。此时指挥官只能有启动时那一轮；
	// 没有任何 native inbox 段落的请求。这就是 4.7 的「入账本身不唤醒」。
	if runs := e2eCommanderRuns(env.p); len(runs) != 1 {
		t.Fatalf("a fact declaration bought a commander round before the message: %+v", runs)
	}
	for _, call := range env.gateway.snapshot() {
		if strings.Contains(call.lastUser, e2eNativeHeader) {
			t.Fatalf("commander received native mail before the executor sent it:\n%s", e2eClip(call.lastUser, 2000))
		}
	}
	// 只在测试放行之后才真正 POST 那条消息；从这一刻起才允许观察者唤醒。
	reportAt := time.Now()
	close(reportGate)

	// 发送时写 IOA：记录的目标是项目作用域的 commander 哨兵，正文里带 fact id。
	var record ioa.Record
	recordDeadline := time.Now().Add(30 * time.Second)
	for {
		rec, found := e2eFindNativeRecord(env.h, env.p.ID, fact.ID)
		if found {
			record = rec
			break
		}
		if time.Now().After(recordDeadline) {
			t.Fatalf("no send-time IOA record for fact %s.\n%s", fact.ID, e2eDiagnostics(env, in.ID, runID))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if target := record.Envelope.Target.SessionID; target != commanderSentinel(env.p.ID) {
		t.Fatalf("send-time record target = %q, want the commander sentinel %q", target, commanderSentinel(env.p.ID))
	}
	identity := e2eNativeIdentity(record)

	// observer 的轮询间隔是 5s，Wake 之后还要走一个 debounce 窗口；等指挥官
	// 请求真正到达网关，再断言它的输入内容与时间上界。
	e2eWaitCondition(t, 20*time.Second, "the commander round carrying the native message", func() bool {
		script.mu.Lock()
		defer script.mu.Unlock()
		return !script.readAt.IsZero()
	})

	script.mu.Lock()
	declaredAt, sentAt, readAt, readPrompt := script.declaredAt, script.sentAt, script.readAt, script.readPrompt
	script.mu.Unlock()
	if declaredAt.IsZero() || sentAt.IsZero() {
		t.Fatalf("script was not fully driven: declared=%v sent=%v", declaredAt, sentAt)
	}
	if readAt.IsZero() {
		var calls []string
		for _, call := range env.gateway.snapshot() {
			calls = append(calls, fmt.Sprintf("%s user=%.60q", call.at.Format(time.RFC3339Nano), call.lastUser))
		}
		t.Fatalf("commander never received the native message; calls=%v", calls)
	}
	// 所有带 native inbox 段的指挥官请求都必须发生在消息放行之后。
	for _, call := range env.gateway.snapshot() {
		if strings.Contains(call.lastUser, e2eNativeHeader) && call.at.Before(reportAt) {
			t.Fatalf("commander received native mail before it was sent: %v < %v", call.at, reportAt)
		}
	}
	// 下一轮输入真的带上了消息正文、fact id 与应用身份 message_id。
	for _, want := range []string{
		e2eNativeHeader,
		"运行中入账事实 fact=" + fact.ID,
		"message_id=" + identity,
		"from=" + collab.ParticipantID(in.ID),
	} {
		if !strings.Contains(readPrompt, want) {
			t.Fatalf("commander round input misses %q:\n%s", want, e2eClip(readPrompt, 4000))
		}
	}
	upper := e2eObserverInterval + e2eDebounce + 3*time.Second
	if elapsed := readAt.Sub(reportAt); elapsed > upper {
		t.Fatalf("message reached the commander in %s, over the %s bound (observer %s + debounce %s + 3s)",
			elapsed, upper, e2eObserverInterval, e2eDebounce)
	} else {
		t.Logf("in-run fact %s reached the commander in %s (bound %s; send tool result at %s)",
			fact.ID, elapsed, upper, sentAt.Format(time.RFC3339Nano))
	}
	// 指挥官轮次跑完并消费了 native_request：同一封邮件不会在下一轮重复
	// 唤醒（store 的 NativeMailThrough）。这里只排除 native_request，执行者
	// 还在跑，不能要求整个 attention 为空。
	e2eWaitCondition(t, 20*time.Second, "the native_request round to settle", func() bool {
		runs := e2eCommanderRuns(env.p)
		return len(runs) >= 2 && runs[len(runs)-1].Status != model.RunRunning
	})
	commanderRuns := e2eCommanderRuns(env.p)
	if last := commanderRuns[len(commanderRuns)-1]; last.Status != model.RunDone {
		t.Fatalf("the native_request round did not finish cleanly: %+v", last)
	}
	// 轮末的 CompleteCommanderAttention 比 run 行落盘晚一步；等这一步完成，
	// 同一封邮件才不会在下一轮重复唤醒（store 的 NativeMailThrough）。
	e2eWaitCondition(t, 10*time.Second, "native_request to be consumed by the round", func() bool {
		return !e2eHasReason(env.p.Store.CommanderAttention(), "native_request")
	})
}

// continue 路径：执行者因空转被控制面停下（pending + watchdog 戳）后，指挥官
// 发来的消息在发送时写进 IOA；操作员 continue 续跑时，下一轮从 native inbox
// 读到它，旧 harness 会话保留。
func TestHarnessContinueRunKeepsIoaInboxMessage(t *testing.T) {
	script := &continueScript{block: make(chan struct{})}
	env := newE2EEnv(t, script.onCall)
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "E2E-CONTINUE-WORKER 续跑收件",
		Description: "验证 continue 的下一轮仍能读到 IOA 未读消息",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	// harness 会话标记先落盘（运行开始即写），随后模型请求被网关挂住。
	// Wait for the FIRST MODEL REQUEST, not just the opened session: a cancel that
	// lands between OpenSession and the accepted turn takes the "first turn never
	// submitted" branch, which closes the session and removes the marker — the
	// resume this case exercises would have no trajectory to point at. The fake
	// gateway only sees the request after the host accepted the turn, so
	// firstSeen is that proof (the ledger's SessionTurn is written only when the
	// executor returns, i.e. after the cancel).
	caseDir := filepath.Join(env.p.CaseDir, in.ID)
	e2eWaitCondition(t, 30*time.Second, "the harness session marker and accepted turn", func() bool {
		_, err := os.Stat(filepath.Join(caseDir, ".saker", "aop-session.json"))
		if err != nil {
			return false
		}
		script.mu.Lock()
		defer script.mu.Unlock()
		return script.firstSeen
	})
	oldRun, ok := env.p.Store.GetRun(runID)
	if !ok || oldRun.Status != model.RunRunning || oldRun.SessionID == "" {
		t.Fatalf("precondition run = %+v", oldRun)
	}
	// 用 model_stall 而不是 watchdog 原因取消：前者同样留下 watchdog 戳并
	// 允许 continue，但不会触发 redispatchAfterCancel 自动再起一轮。
	if err := env.k.srv.CancelRunWithCause(runID, model.CancelCauseModelStall, "E2E 模拟空转停止"); err != nil {
		t.Fatalf("cancel executor run: %v", err)
	}
	stopped := e2eWaitRun(t, env.p, runID, 30*time.Second)
	if stopped.Status != model.RunCanceled {
		t.Fatalf("stopped run = %+v, want canceled", stopped)
	}
	e2eWaitCondition(t, 20*time.Second, "the intent to carry the watchdog stamp", func() bool {
		cur, ok := env.p.Store.GetIntent(in.ID)
		return ok && cur.Status == model.StatusPending && cur.StoppedBy == model.StopActorWatchdog
	})

	// 指挥官在目标没有活跃 run 时发消息：发送时写 IOA（目标哨兵），不进账本队列。
	ident := env.commanderSendIdentity()
	rec := env.callAgent(ident, "/messages", map[string]any{
		"to": collab.ParticipantID(in.ID), "kind": "question",
		"text": "E2E-CONTINUE-MSG 续跑时确认这条 IOA 消息", "idempotency_key": "e2e-continue-1",
	})
	if rec.Code < 200 || rec.Code >= 300 {
		t.Fatalf("commander message = %d %s", rec.Code, rec.Body.String())
	}
	participant := collab.ParticipantID(in.ID)
	var inbox api.NativeMessage
	e2eWaitCondition(t, 20*time.Second, "the message in the intent's native inbox", func() bool {
		msgs, err := env.h.nativeInbox(env.k, participant, "")
		if err != nil || len(msgs) == 0 {
			return false
		}
		for _, m := range msgs {
			if strings.Contains(m.Text, "E2E-CONTINUE-MSG") {
				inbox = m
				return true
			}
		}
		return false
	})
	// 取消与续跑都读同一个会话标记；等标记可读（canonical CanResume）再 continue，
	// 避免在写标记的瞬间读到“没有可续会话”。
	e2eWaitCondition(t, 10*time.Second, "the harness session marker to be resumable", func() bool {
		return aopexec.CanResume(caseDir)
	})

	rec = env.callConsole(http.MethodPost, "/intents/"+in.ID+"/continue", map[string]any{
		"note": "E2E-CONTINUE-NOTE 按 IOA 未读消息继续",
	})
	if rec.Code != http.StatusAccepted {
		marker := filepath.Join(caseDir, ".saker", "aop-session.json")
		raw, statErr := os.ReadFile(marker)
		t.Fatalf("continue = %d %s; resumable=%v marker=%q (%v)",
			rec.Code, rec.Body.String(), aopexec.CanResume(caseDir), raw, statErr)
	}
	var continued struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &continued); err != nil || continued.RunID == "" {
		t.Fatalf("continue response = %s (%v)", rec.Body.String(), err)
	}
	newRun := e2eWaitRun(t, env.p, continued.RunID, 90*time.Second)
	if newRun.Status != model.RunDone {
		t.Fatalf("continued run = %+v, want done", newRun)
	}
	if newRun.SessionID != oldRun.SessionID {
		t.Fatalf("continue opened a new session: %q -> %q", oldRun.SessionID, newRun.SessionID)
	}

	script.mu.Lock()
	prompt := script.continuePrompt
	script.mu.Unlock()
	if prompt == "" {
		t.Fatal("the continued run never reached the model")
	}
	for _, want := range []string{
		"E2E-CONTINUE-NOTE",
		"E2E-CONTINUE-MSG 续跑时确认这条 IOA 消息",
		"message_id=" + e2eNativeIdentityOfMessage(inbox),
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("continued run input misses %q:\n%s", want, e2eClip(prompt, 4000))
		}
	}
	// 消息只被注入一次：游标推进到这条记录，记录本身仍在 IOA（没丢）。
	if cursor := env.p.Store.NativeInboxCursor(participant); cursor != inbox.IOAMessageID {
		t.Fatalf("native cursor = %q, want %q", cursor, inbox.IOAMessageID)
	}
	t.Logf("continue: session %s kept; message_id=%s injected once", newRun.SessionID, e2eNativeIdentityOfMessage(inbox))
}

// steer 路径：执行者仍在运行（正被模型请求挂住）时操作员 steer，旧 run 被
// 取消、新 run 续同一会话；steer 的指示与引用事实出现在下一轮输入里。
func TestHarnessSteerRunResumesSessionAndCarriesInstruction(t *testing.T) {
	script := &steerScript{block: make(chan struct{})}
	env := newE2EEnv(t, script.onCall)
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "E2E-STEER-WORKER 转续话",
		Description: "验证 steer 会取消当前 run 并续同一 harness 会话",
	})
	if err != nil {
		t.Fatal(err)
	}
	oldRunID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	e2eWaitCondition(t, 60*time.Second, "the in-run fact declaration", func() bool {
		_, ok := env.p.Store.FindDeclaration(in.ID, "", "e2e-live")
		return ok
	})
	fact, _ := env.p.Store.FindDeclaration(in.ID, "", "e2e-live")
	e2eWaitCondition(t, 30*time.Second, "the run session to be recorded", func() bool {
		run, ok := env.p.Store.GetRun(oldRunID)
		return ok && run.Status == model.RunRunning && run.SessionID != ""
	})
	oldRun, ok := env.p.Store.GetRun(oldRunID)
	if !ok || oldRun.Status != model.RunRunning {
		t.Fatalf("precondition run = %+v", oldRun)
	}

	rec := env.callConsole(http.MethodPost, "/intents/"+in.ID+"/steer", map[string]any{
		"note":     "E2E-STEER-NOTE 按新证据换一条路",
		"ref_fact": fact.ID,
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("steer = %d %s", rec.Code, rec.Body.String())
	}
	var steered struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &steered); err != nil || steered.RunID == "" {
		t.Fatalf("steer response = %s (%v)", rec.Body.String(), err)
	}
	newRun := e2eWaitRun(t, env.p, steered.RunID, 90*time.Second)
	if newRun.Status != model.RunDone {
		t.Fatalf("steered run = %+v, want done", newRun)
	}
	e2eWaitCondition(t, 20*time.Second, "the old run's steer cancellation", func() bool {
		cur, ok := env.p.Store.GetRun(oldRunID)
		return ok && cur.Status == model.RunCanceled && cur.CancelCause == model.CancelCauseSteer
	})
	if newRun.SessionID != oldRun.SessionID {
		t.Fatalf("steer did not resume the session: %q -> %q", oldRun.SessionID, newRun.SessionID)
	}
	script.mu.Lock()
	prompt := script.steerPrompt
	script.mu.Unlock()
	if prompt == "" {
		t.Fatal("the steered run never reached the model")
	}
	for _, want := range []string{"E2E-STEER-NOTE", "引用事实（消息附带", fact.ID} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("steered run input misses %q:\n%s", want, e2eClip(prompt, 4000))
		}
	}
	t.Logf("steer: session %s kept; old run canceled by steer; note+fact in %d-byte turn input",
		newRun.SessionID, len(prompt))
}

// 新意图路径：新会话只有任务书与挂载事实。执行者前一 run 声明的事实通过
// from_fact_ids 挂到新意图；新 run 的 provider 请求里能看到 fact id 与摘要，
// 但看不到父 run 的会话内容。
func TestHarnessNewIntentStartsWithOnlyBriefAndMountedFacts(t *testing.T) {
	script := &newIntentScript{}
	env := newE2EEnv(t, script.onCall)
	parent, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "E2E-NEWINT-PARENT 声明事实",
		Description: "为下一条新意图产出一条可挂载的事实",
	})
	if err != nil {
		t.Fatal(err)
	}
	parentRunID, err := env.k.srv.StartRun(parent.ID)
	if err != nil {
		t.Fatalf("start parent run: %v", err)
	}
	parentRun := e2eWaitRun(t, env.p, parentRunID, 60*time.Second)
	if parentRun.Status != model.RunDone {
		t.Fatalf("parent run = %+v, want done", parentRun)
	}
	fact, ok := env.p.Store.FindDeclaration(parent.ID, "", "e2e-live")
	if !ok {
		t.Fatal("parent declaration missing")
	}

	rec := env.callConsole(http.MethodPost, "/intents", map[string]any{
		"title":         "E2E-NEWINT-CHILD 新意图",
		"description":   "只带任务书与挂载事实重新开始",
		"from_fact_ids": []string{fact.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create intent = %d %s", rec.Code, rec.Body.String())
	}
	var child model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &child); err != nil || child.ID == "" {
		t.Fatalf("create intent response = %s (%v)", rec.Body.String(), err)
	}
	rec = env.callConsole(http.MethodPost, "/intents/"+child.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start child = %d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil || started.RunID == "" {
		t.Fatalf("start child response = %s (%v)", rec.Body.String(), err)
	}
	childRun := e2eWaitRun(t, env.p, started.RunID, 60*time.Second)
	if childRun.Status != model.RunDone {
		t.Fatalf("child run = %+v, want done", childRun)
	}
	if childRun.SessionID == "" || childRun.SessionID == parentRun.SessionID {
		t.Fatalf("new intent reused the parent session: parent=%q child=%q", parentRun.SessionID, childRun.SessionID)
	}
	if childRun.ContinuedFrom != "" {
		t.Fatalf("new intent is a continuation of %q", childRun.ContinuedFrom)
	}

	script.mu.Lock()
	childCall := script.childCall
	script.mu.Unlock()
	if childCall.lastUser == "" {
		t.Fatal("child run never reached the model")
	}
	for _, want := range []string{
		"E2E-NEWINT-CHILD 新意图",
		"## 派生自这些事实",
		fact.ID,
		fact.Summary,
	} {
		if !strings.Contains(childCall.lastUser, want) {
			t.Fatalf("child prompt misses %q:\n%s", want, e2eClip(childCall.lastUser, 4000))
		}
	}
	// 新会话：整段请求里不应出现父 run 的任务文本或父会话消息。
	if strings.Contains(childCall.allText, "E2E-NEWINT-PARENT") {
		t.Fatalf("child request carries the parent session's task text:\n%s", e2eClip(childCall.allText, 4000))
	}
	t.Logf("new intent: parent session %s -> child session %s; child prompt %d bytes with mounted fact %s",
		parentRun.SessionID, childRun.SessionID, len(childCall.lastUser), fact.ID)
}

// e2eFindNativeRecord 在 hub 观察到的记录里找一条「发给本项目指挥官哨兵、
// 正文含 factID」的 v1 message。消息身份只从 IOA 记录取，不依赖账本消息行。
func e2eFindNativeRecord(h *hub, projectID, factID string) (ioa.Record, bool) {
	records, err := h.nativeIOARecords()
	if err != nil {
		return ioa.Record{}, false
	}
	for _, rec := range records {
		if rec.Error != "" || rec.Envelope == nil || rec.Envelope.Event != ioa.EventMessage {
			continue
		}
		if rec.Envelope.Target.SessionID != commanderSentinel(projectID) {
			continue
		}
		text, _ := rec.Content["text"].(string)
		if !strings.Contains(text, factID) {
			continue
		}
		return rec, true
	}
	return ioa.Record{}, false
}

// e2eNativeIdentity mirrors api.nativeMessageIdentity: the v1 envelope event id
// is what the receiving model quotes; the transport id is only the cursor key.
func e2eNativeIdentity(rec ioa.Record) string {
	if rec.Envelope != nil && strings.TrimSpace(rec.Envelope.ID) != "" {
		return rec.Envelope.ID
	}
	return rec.IOAMessageID
}

func e2eNativeIdentityOfMessage(m api.NativeMessage) string {
	if id := strings.TrimSpace(m.EventID); id != "" {
		return id
	}
	return m.IOAMessageID
}

func e2eHasReason(batch store.AttentionBatch, code string) bool {
	for _, reason := range batch.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

// commanderSendIdentity mints the same shape of credential StartCommander gives
// a live commander session, so a test can drive the real participant route as
// the commander without scraping the private token.
func (e *e2eEnv) commanderSendIdentity() collab.Identity {
	e.t.Helper()
	ident, err := e.h.cfg.Collab.Issue(collab.Identity{
		ProjectID: e.p.ID, ParticipantID: collab.CommanderID, RunID: "e2e-commander-send",
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return ident
}

// continueScript keeps the first executor run in flight until it is canceled,
// then records the continuation prompt.
type continueScript struct {
	mu             sync.Mutex
	block          <-chan struct{}
	firstSeen      bool
	continuePrompt string
}

func (s *continueScript) onCall(call e2eModelCall) e2eReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(call.lastUser, "E2E-CONTINUE-NOTE"):
		if s.continuePrompt == "" {
			s.continuePrompt = call.lastUser
		}
		return e2eReply{text: "continued"}
	case strings.Contains(call.lastUser, "E2E-CONTINUE-WORKER") && !s.firstSeen:
		s.firstSeen = true
		return e2eReply{wait: s.block}
	default:
		return e2eReply{text: "ok"}
	}
}

// steerScript declares the fact, then keeps the run alive until the test steers.
type steerScript struct {
	mu            sync.Mutex
	block         <-chan struct{}
	declareIssued bool
	held          bool
	steerPrompt   string
}

func (s *steerScript) onCall(call e2eModelCall) e2eReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(call.lastUser, "E2E-STEER-NOTE"):
		if s.steerPrompt == "" {
			s.steerPrompt = call.lastUser
		}
		return e2eReply{text: "steered"}
	case strings.Contains(call.lastUser, "E2E-STEER-WORKER") && strings.Contains(call.toolResult, "@@DECL-END") && !s.held:
		s.held = true
		return e2eReply{wait: s.block}
	case strings.Contains(call.lastUser, "E2E-STEER-WORKER") && !s.declareIssued:
		s.declareIssued = true
		return e2eReply{callID: "e2e-call-steer-declare", command: e2eDeclareScript}
	default:
		return e2eReply{text: "ok"}
	}
}

// newIntentScript records the child run's provider request.
type newIntentScript struct {
	mu            sync.Mutex
	declareIssued bool
	childCall     e2eModelCall
}

func (s *newIntentScript) onCall(call e2eModelCall) e2eReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(call.lastUser, "E2E-NEWINT-CHILD"):
		if s.childCall.lastUser == "" {
			s.childCall = call
		}
		return e2eReply{text: "child done"}
	case strings.Contains(call.lastUser, "E2E-NEWINT-PARENT") && strings.Contains(call.toolResult, "@@DECL-END"):
		return e2eReply{text: "parent done"}
	case strings.Contains(call.lastUser, "E2E-NEWINT-PARENT") && !s.declareIssued:
		s.declareIssued = true
		return e2eReply{callID: "e2e-call-newint-declare", command: e2eDeclareScript}
	default:
		return e2eReply{text: "ok"}
	}
}

func e2eClip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// e2eDiagnostics is failure-only evidence: what the run did, what the fake
// gateway saw, and what the real IOA observer recorded.
func e2eDiagnostics(env *e2eEnv, intentID, runID string) string {
	var b strings.Builder
	if run, ok := env.p.Store.GetRun(runID); ok {
		fmt.Fprintf(&b, "run id=%s status=%s session=%q exit_reason=%q last_event=%q\n",
			run.ID, run.Status, run.SessionID, run.ExitReason, run.LastEventText)
	}
	if in, ok := env.p.Store.GetIntent(intentID); ok {
		fmt.Fprintf(&b, "intent id=%s status=%s stopped_by=%q stopped_reason=%q run=%s\n",
			in.ID, in.Status, in.StoppedBy, in.StoppedReason, in.RunID)
	}
	b.WriteString("gateway calls:\n")
	calls := env.gateway.snapshot()
	for i, call := range calls {
		if i < len(calls)-6 {
			continue
		}
		fmt.Fprintf(&b, "  [%d] user=%.200q\n       tool=%.1200q\n", i, call.lastUser, call.toolResult)
	}
	records, err := env.h.nativeIOARecords()
	fmt.Fprintf(&b, "project=%q commander_sentinel=%q observer records=%d err=%v\n",
		env.p.ID, commanderSentinel(env.p.ID), len(records), err)
	for _, rec := range records {
		target := ""
		if rec.Envelope != nil {
			target = rec.Envelope.Target.SessionID
		}
		text, _ := rec.Content["text"].(string)
		fmt.Fprintf(&b, "  id=%s target=%q event=%q kind=%q error=%q text=%.300q\n",
			rec.IOAMessageID, target, e2eNativeIdentity(rec), rec.Envelope.Event, rec.Error, text)
	}
	return b.String()
}
