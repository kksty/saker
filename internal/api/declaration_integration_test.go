package api

// Joint acceptance for the structured declaration entry (docs/02 step 3).
//
// The declaring process is the real harness's bash tool subprocess: the harness
// injects CYBER_INVOCATION_SESSION/TURN/CALL at the tool boundary, the control
// plane injects SAKER_AUTH/SAKER_AGENT through its per-turn tool environment,
// and curl posts one declaration per request. Nothing in the request is taken
// from model prose: Saker proves the run from the credential and proves the
// session/turn/call from the journal it wrote itself. That is the one property a
// file line cannot carry, so it has to be checked across a process boundary,
// not with an in-process request fixture.
//
// The scripted gateway only decides *what the model says* (which curl commands,
// in which order). The harness, its tool subprocess, the Saker mux, the journal
// and the ledger are the real ones. Opt in with SAKER_HARNESS_BIN and
// SAKER_SCAN_BIN; the test skips without the pair, like the other real-harness
// integration tests.

import (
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
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
)

// declarationHarnessCall is one provider request seen by the scripted gateway.
type declarationHarnessCall struct {
	lastUser   string
	toolResult string
	stream     bool
}

// declarationHarnessGateway drives the same protocol steps a real executor
// takes, without scripting the control plane or the harness:
//
//	call 1: declare A, repeat A, declare B, declare C with a missing proof,
//	        submit a forged call id, save the invocation identity for replay
//	call 2: correct A under the same declaration id (a second tool call/turn)
//
// The commands read only environment variables the platform itself exported.
type declarationHarnessGateway struct {
	logf func(string, ...any)

	mu       sync.Mutex
	calls    []declarationHarnessCall
	commands []string
	started  bool
}

func (g *declarationHarnessGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	call := declarationHarnessCall{stream: req.Stream}
	for _, message := range req.Messages {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(message, &m) != nil {
			continue
		}
		text := ""
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			text = s
		} else {
			var parts []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(m.Content, &parts) == nil {
				for _, part := range parts {
					text += part.Text
				}
			}
		}
		switch m.Role {
		case "tool":
			// Only the newest tool result decides the next step; older results
			// stay in the history.
			call.toolResult = text
		case "user":
			if strings.TrimSpace(text) != "" {
				call.lastUser = text
			}
		}
	}
	g.mu.Lock()
	g.calls = append(g.calls, call)
	g.mu.Unlock()
	if g.logf != nil {
		g.logf("gateway: tool_result=%q", declarationClip(call.toolResult, 160))
	}

	g.mu.Lock()
	issued := len(g.commands)
	started := g.started
	g.mu.Unlock()
	// The host probes the provider before the run starts; that request is not
	// the executor's turn and must not consume the script.
	taskTurn := strings.Contains(call.lastUser, "结构化声明联调")
	switch {
	case !started && taskTurn:
		g.mu.Lock()
		g.started = true
		g.mu.Unlock()
		g.issue(w, req.Stream, "call_decl_1", declarationFirstCallScript)
	case !started:
		handoffHarnessWriteText(w, req.Stream, "ok")
	case issued == 1 && strings.Contains(call.toolResult, "@@FORGED"):
		g.issue(w, req.Stream, "call_decl_2", declarationCorrectionScript)
	case issued >= 2 || strings.Contains(call.toolResult, "@@A2"):
		handoffHarnessWriteText(w, req.Stream, "done")
	default:
		// The tool reported something unexpected; stop instead of looping until
		// the harness turn guard ends the round with a generic error.
		handoffHarnessWriteText(w, req.Stream, "declaration protocol loop")
	}
}

func (g *declarationHarnessGateway) issue(w http.ResponseWriter, stream bool, callID, command string) {
	g.mu.Lock()
	g.commands = append(g.commands, command)
	g.mu.Unlock()
	handoffHarnessWriteToolCall(w, stream, callID, "bash", `{"command":`+handoffHarnessJSONString(command)+`}`)
}

func (g *declarationHarnessGateway) snapshot() ([]declarationHarnessCall, []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]declarationHarnessCall(nil), g.calls...), append([]string(nil), g.commands...)
}

// declarationFirstCallScript declares four observations through one bash call:
// two distinct declaration ids (A and B), an exact repeat of A, a declaration
// whose declared proof does not exist, and a forgery that claims a call id the
// journal never recorded. The invocation ids come only from the environment.
const declarationFirstCallScript = `set -u
post() { curl -sS -X POST -H "$SAKER_AUTH" -H 'Content-Type: application/json' --data "$1" "$SAKER_AGENT/declarations"; }
mk() { printf '{"session_id":"%s","turn_id":"%s","call_id":"%s","declaration_id":"%s",%s}' "$CYBER_INVOCATION_SESSION" "$CYBER_INVOCATION_TURN" "$CYBER_INVOCATION_CALL" "$1" "$2"; }
cat > proof.txt <<'PROOF'
id=1' or '1'='1
PROOF
echo '@@A1'; post "$(mk decl-a '"kind":"vuln","title":"SQL 注入","summary":"id 参数可注入","evidence":["proof.txt"]')"; echo
echo '@@A1-REPEAT'; post "$(mk decl-a '"kind":"vuln","title":"SQL 注入","summary":"id 参数可注入","evidence":["proof.txt"]')"; echo
echo '@@B1'; post "$(mk decl-b '"kind":"cred","title":"运维口令","summary":"从配置读到口令","evidence":["proof.txt"]')"; echo
echo '@@PB1'; post "$(mk decl-pb '"kind":"playbook","title":"批量枚举端点","summary":"目标允许出错且端点有序时","doc":"for i in 1 2 3; do curl -s /$i; done","tags":["technique:enum"],"from_fact_ids":["decl-a"]')"; echo
echo '@@C1'; post "$(mk decl-c '"kind":"note","title":"缺证据观察","summary":"疑似路径存在","evidence":["missing-proof.txt"]')"; echo
echo '@@FORGED'; curl -sS -X POST -H "$SAKER_AUTH" -H 'Content-Type: application/json' --data "$(printf '{"session_id":"%s","turn_id":"%s","call_id":"forged-call","declaration_id":"decl-forged","kind":"vuln","title":"伪造调用"}' "$CYBER_INVOCATION_SESSION" "$CYBER_INVOCATION_TURN")" "$SAKER_AGENT/declarations"; echo
printf '%s\n%s\n%s\n%s\n' "$SAKER_AUTH" "$CYBER_INVOCATION_SESSION" "$CYBER_INVOCATION_TURN" "$CYBER_INVOCATION_CALL" > .saker/replay.txt
echo '@@DONE'
`

// declarationCorrectionScript re-declares A with a corrected summary from a
// later tool call. The invocation metadata moves to this call; the assertion
// version is what has to change.
const declarationCorrectionScript = `set -u
post() { curl -sS -X POST -H "$SAKER_AUTH" -H 'Content-Type: application/json' --data "$1" "$SAKER_AGENT/declarations"; }
mk() { printf '{"session_id":"%s","turn_id":"%s","call_id":"%s","declaration_id":"%s",%s}' "$CYBER_INVOCATION_SESSION" "$CYBER_INVOCATION_TURN" "$CYBER_INVOCATION_CALL" "$1" "$2"; }
echo '@@A2'; post "$(mk decl-a '"kind":"vuln","title":"SQL 注入","summary":"id 与 sort 参数可注入","evidence":["proof.txt"]')"; echo
`

// declarationAgentGate mounts the participant surface the way cmd/saker does:
// the bearer token resolves to the run's identity and the project in the URL
// must match. The declaration handler then reads the journal, not the request.
func declarationAgentGate(s *Server) http.Handler {
	prefix := "/agent/" + s.Project.ID + "/api"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok || !strings.HasPrefix(rest, "/") {
			http.NotFound(w, r)
			return
		}
		token := ""
		if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
		}
		ident, ok := s.Collab.Resolve(token)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "协作令牌无效或已过期")
			return
		}
		if ident.ProjectID != s.Project.ID {
			writeErr(w, http.StatusForbidden, "协作令牌不属于这个项目")
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/api" + rest
		r2.URL.RawPath = ""
		r2 = r2.WithContext(WithIdentity(r2.Context(), ident))
		s.AgentHandler().ServeHTTP(w, r2)
	})
}

// declarationResponses splits the bash output into "@@marker" → JSON body.
func declarationResponses(t *testing.T, output string) map[string]string {
	t.Helper()
	out := map[string]string{}
	marker := ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "@@") {
			marker = line
			out[marker] = ""
			continue
		}
		if marker != "" && line != "" && out[marker] == "" {
			out[marker] = line
		}
	}
	return out
}

func TestHarnessStructuredDeclarationJointAcceptance(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the structured declaration joint acceptance")
	}

	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)

	// The real HTTP surface the tool subprocess reaches: /agent/<project>/api.
	agent := httptest.NewServer(declarationAgentGate(s))
	defer agent.Close()
	s.APIBase = agent.URL

	gateway := &declarationHarnessGateway{logf: t.Logf}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "fixture.yaml")
	configBody := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(configBody), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	h, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: dir, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start real harness: %v", err)
	}
	defer h.Stop()
	s.Exec = &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status

	in, err := p.Store.CreateIntent(model.Intent{Title: "结构化声明联调", Description: "按任务书验证结构化声明入口"})
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(s.CaseRoot, in.ID)
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	waitRun(t, p, runID)
	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatalf("run %s missing", runID)
	}
	if run.Status != model.RunDone {
		t.Fatalf("run did not finish cleanly: %+v", run)
	}

	calls, commands := gateway.snapshot()
	if len(commands) != 2 {
		t.Fatalf("scripted protocol issued %d tool calls, want 2: %v", len(commands), commands)
	}
	// Everything below is read from the tool's own output plus the ledger. The
	// last call's result is the correction; the first script's result sits on
	// the call before it.
	output := ""
	for _, c := range calls {
		if strings.Contains(c.toolResult, "@@A1") {
			output = c.toolResult
		}
	}
	if output == "" {
		t.Fatalf("first declaration script produced no output; calls=%d commands=%v", len(calls), commands)
	}
	responses := declarationResponses(t, output)
	for _, marker := range []string{"@@A1", "@@A1-REPEAT", "@@B1", "@@PB1", "@@C1", "@@FORGED"} {
		if responses[marker] == "" {
			t.Fatalf("missing response for %s; tool output:\n%s\ncommands=%v", marker, output, commands)
		}
	}
	if !strings.Contains(responses["@@A1"], `"changed":true`) {
		t.Fatalf("A1 = %s", responses["@@A1"])
	}
	if !strings.Contains(responses["@@A1-REPEAT"], `"changed":false`) {
		t.Fatalf("repeating the same declaration changed the ledger: %s", responses["@@A1-REPEAT"])
	}
	if !strings.Contains(responses["@@B1"], `"changed":true`) {
		t.Fatalf("B1 = %s", responses["@@B1"])
	}
	if !strings.Contains(responses["@@PB1"], `"playbook_id"`) || strings.Contains(responses["@@PB1"], `"fact_id"`) {
		t.Fatalf("playbook declaration did not land in the playbook table: %s", responses["@@PB1"])
	}
	if !strings.Contains(responses["@@C1"], `"changed":true`) || !strings.Contains(responses["@@C1"], `"warnings"`) {
		t.Fatalf("partial failure was not reported as a warning: %s", responses["@@C1"])
	}
	if !strings.Contains(responses["@@FORGED"], `"code":"invocation_mismatch"`) {
		t.Fatalf("forged call id was not refused: %s", responses["@@FORGED"])
	}

	// The invocation ids the harness exported are the run's own session and the
	// tool call ids Saker wrote into the journal.
	replayRaw, err := os.ReadFile(filepath.Join(workDir, ".saker", "replay.txt"))
	if err != nil {
		t.Fatalf("replay identity was not saved: %v", err)
	}
	replay := strings.Split(strings.TrimSpace(string(replayRaw)), "\n")
	if len(replay) != 4 {
		t.Fatalf("replay identity = %q", replayRaw)
	}
	if replay[1] != run.SessionID {
		t.Fatalf("harness tool session %q != run session %q", replay[1], run.SessionID)
	}
	if replay[3] != "call_decl_1" {
		t.Fatalf("harness tool call id = %q, want call_decl_1", replay[3])
	}

	factA, ok := p.Store.FindDeclaration(in.ID, "", "decl-a")
	if !ok {
		t.Fatal("declaration A is missing")
	}
	if factA.Invocation == nil || factA.Invocation.RunID != runID ||
		factA.Invocation.SessionID != run.SessionID ||
		factA.Invocation.TurnID != replay[2] ||
		factA.Invocation.CallID != "call_decl_2" {
		t.Fatalf("corrected A invocation = %+v", factA.Invocation)
	}
	if factA.ClaimVersion != 2 || factA.Summary != "id 与 sort 参数可注入" {
		t.Fatalf("corrected A = version %d summary %q", factA.ClaimVersion, factA.Summary)
	}

	factB, ok := p.Store.FindDeclaration(in.ID, "", "decl-b")
	if !ok {
		t.Fatal("declaration B is missing")
	}
	if factB.Invocation == nil || factB.Invocation.CallID != "call_decl_1" ||
		factB.Invocation.SessionID != run.SessionID {
		t.Fatalf("B invocation = %+v (same tool call as A's first declaration)", factB.Invocation)
	}
	if factB.ClaimVersion != 1 {
		t.Fatalf("B version = %d", factB.ClaimVersion)
	}

	factC, ok := p.Store.FindDeclaration(in.ID, "", "decl-c")
	if !ok {
		t.Fatal("declaration C (missing proof) is missing")
	}
	if len(factC.EvidenceIDs) != 0 || len(factC.Refs) != 1 ||
		!strings.Contains(factC.Refs[0].Locator, "missing-proof.txt") {
		t.Fatalf("missing proof = ids %v refs %+v", factC.EvidenceIDs, factC.Refs)
	}

	playbooks := p.Store.Playbooks()
	if len(playbooks) != 1 {
		t.Fatalf("playbooks = %d, want the declared tactic only: %+v", len(playbooks), playbooks)
	}
	pb := playbooks[0]
	if pb.Title != "批量枚举端点" || pb.SourceRunID != runID ||
		len(pb.FromFactIDs) != 1 || pb.FromFactIDs[0] != factA.ID {
		t.Fatalf("declared playbook = %+v", pb)
	}

	if _, ok := p.Store.FindDeclaration(in.ID, "", "decl-forged"); ok {
		t.Fatal("forged invocation wrote a fact")
	}
	// The finish path also records the tool's own output file as a derived
	// artifact note; that is not a declaration and does not carry an identity.
	declared := 0
	for _, fact := range p.Store.ListFacts(in.ID, 0) {
		if fact.Origin == model.OriginDeclared {
			declared++
		}
	}
	if declared != 3 {
		t.Fatalf("declared facts = %d, want A/B/C only: %+v", declared, p.Store.ListFacts(in.ID, 0))
	}

	// Evidence was preserved at the entry, from the tool's own working copy.
	if len(factA.EvidenceIDs) != 1 || len(factB.EvidenceIDs) != 1 {
		t.Fatalf("evidence A=%v B=%v", factA.EvidenceIDs, factB.EvidenceIDs)
	}
	ev, ok := p.Store.EvidenceByID(factA.EvidenceIDs[0])
	if !ok || ev.Digest == "" || ev.RunID != runID {
		t.Fatalf("preserved evidence = %+v", ev)
	}
	if factB.EvidenceIDs[0] != factA.EvidenceIDs[0] {
		t.Fatalf("same digest did not reuse the preserved evidence: %v vs %v", factA.EvidenceIDs, factB.EvidenceIDs)
	}

	// A declaration submitted after the run settled is refused even with the
	// exact credential and invocation ids the tool used. This is the cancel /
	// rotation path: the run is no longer current, so it cannot write history.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, statErr := os.Stat(filepath.Join(workDir, ".saker", "auth")); os.IsNotExist(statErr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run credential was not revoked at settle")
		}
		time.Sleep(50 * time.Millisecond)
	}
	late := fmt.Sprintf(`{"session_id":%q,"turn_id":%q,"call_id":%q,"declaration_id":"decl-a","kind":"vuln","title":"SQL 注入","summary":"迟到提交"}`,
		replay[1], replay[2], replay[3])
	req, err := http.NewRequest(http.MethodPost, agent.URL+"/agent/"+p.ID+"/api/declarations", strings.NewReader(late))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", replay[0])
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatalf("late submission was accepted: %s", body)
	}
	still, _ := p.Store.FindDeclaration(in.ID, "", "decl-a")
	if still.ClaimVersion != 2 || still.Summary != "id 与 sort 参数可注入" {
		t.Fatalf("late submission changed the ledger: %+v", still)
	}
	t.Logf("joint acceptance: calls=%d facts=3 evidence=%s late=%d %s",
		len(commands), factA.EvidenceIDs[0], res.StatusCode, declarationClip(string(body), 160))
}

func declarationClip(s string, n int) string {
	return handoffHarnessClip(s, n)
}
