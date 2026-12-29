package main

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

const e2eObserverInterval = 5 * time.Second

const e2eDebounce = time.Second

const e2eNativeHeader = "## 未读消息（IOA）"

const e2eHarnessSkip = "set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the real long-chain acceptance"

type e2eModelCall struct {
	at         time.Time
	stream     bool
	lastUser   string
	toolResult string
	allText    string
}

type e2eGateway struct {
	mu     sync.Mutex
	calls  []e2eModelCall
	onCall func(call e2eModelCall) e2eReply
}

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

func e2eCommanderRuns(p *project.Project) []model.Run {
	out := make([]model.Run, 0)
	for _, run := range p.Store.Runs() {
		if run.Purpose == "commander" {
			out = append(out, run)
		}
	}
	return out
}

type liveFactScript struct {
	mu            sync.Mutex
	declaredAt    time.Time
	sentAt        time.Time
	readAt        time.Time
	readPrompt    string
	declareIssued bool
	reportIssued  bool
	sentSeen      bool
	reportGate    <-chan struct{}
	release       <-chan struct{}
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
		s.declaredAt = call.at
		s.reportIssued = true
		return e2eReply{callID: "e2e-call-report", command: e2eReportScript, wait: s.reportGate}
	case strings.Contains(call.lastUser, e2eLiveWorkerMarker) && strings.Contains(call.toolResult, "@@E2E-SENT") && !s.sentSeen:
		s.sentAt = call.at
		s.sentSeen = true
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
	if runs := e2eCommanderRuns(env.p); len(runs) != 1 {
		t.Fatalf("a fact declaration bought a commander round before the message: %+v", runs)
	}
	for _, call := range env.gateway.snapshot() {
		if strings.Contains(call.lastUser, e2eNativeHeader) {
			t.Fatalf("commander received native mail before the executor sent it:\n%s", e2eClip(call.lastUser, 2000))
		}
	}
	reportAt := time.Now()
	close(reportGate)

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
	for _, call := range env.gateway.snapshot() {
		if strings.Contains(call.lastUser, e2eNativeHeader) && call.at.Before(reportAt) {
			t.Fatalf("commander received native mail before it was sent: %v < %v", call.at, reportAt)
		}
	}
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
	e2eWaitCondition(t, 20*time.Second, "the native_request round to settle", func() bool {
		runs := e2eCommanderRuns(env.p)
		return len(runs) >= 2 && runs[len(runs)-1].Status != model.RunRunning
	})
	commanderRuns := e2eCommanderRuns(env.p)
	if last := commanderRuns[len(commanderRuns)-1]; last.Status != model.RunDone {
		t.Fatalf("the native_request round did not finish cleanly: %+v", last)
	}
	e2eWaitCondition(t, 10*time.Second, "native_request to be consumed by the round", func() bool {
		return !e2eHasReason(env.p.Store.CommanderAttention(), "native_request")
	})
}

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
	if cursor := env.p.Store.NativeInboxCursor(participant); cursor != inbox.IOAMessageID {
		t.Fatalf("native cursor = %q, want %q", cursor, inbox.IOAMessageID)
	}
	t.Logf("continue: session %s kept; message_id=%s injected once", newRun.SessionID, e2eNativeIdentityOfMessage(inbox))
}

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
	for _, want := range []string{"E2E-STEER-NOTE", "引用事实（按需查阅）", fact.ID} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("steered run input misses %q:\n%s", want, e2eClip(prompt, 4000))
		}
	}
	t.Logf("steer: session %s kept; old run canceled by steer; note+fact in %d-byte turn input",
		newRun.SessionID, len(prompt))
}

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
	if strings.Contains(childCall.allText, "E2E-NEWINT-PARENT") {
		t.Fatalf("child request carries the parent session's task text:\n%s", e2eClip(childCall.allText, 4000))
	}
	t.Logf("new intent: parent session %s -> child session %s; child prompt %d bytes with mounted fact %s",
		parentRun.SessionID, childRun.SessionID, len(childCall.lastUser), fact.ID)
}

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
