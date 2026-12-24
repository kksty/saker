package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
)

type probeHostExec struct {
	*aopexec.Executor
	endpoint, token, agent string
}

func (e probeHostExec) TerminalEndpoint(string) (string, string, string, bool) {
	return e.endpoint, e.token, e.agent, true
}

func TestProbeTrackedSessionReadsARealHostTimeline(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the reattachment acceptance")
	}

	s, _, _ := newCommanderServer(t)
	gateway := &historyGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := host.Start(context.Background(), host.Config{
		Bin: bin, NodeBin: scan, Dir: dir, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start harness: %v", err)
	}
	defer h.Stop()

	exec := &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.Exec = probeHostExec{Executor: exec, endpoint: h.Endpoint(), token: h.Token(), agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status

	workDir := filepath.Join(s.CaseRoot, "probe-case")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if _, err := exec.Run(ctx, executor.Request{IntentID: "probe-case", WorkDir: workDir, Node: "local", Prompt: "PROBE-REAL-TIMELINE"}, func(executor.Event) {}); err != nil {
		t.Fatalf("run one turn: %v", err)
	}
	loc, ok := aopexec.ReadSession(workDir)
	if !ok || loc.Session == "" || loc.Turn == "" {
		t.Fatalf("turn left no tracked session pointer: %+v ok=%v", loc, ok)
	}

	got, finalized, _, err := s.probeTrackedSession(ctx, aopexec.SessionInfo{
		Session: loc.Session, URL: h.Endpoint(), Agent: h.Agent(), Turn: loc.Turn,
	})
	if err != nil {
		t.Fatalf("probe real timeline: %v", err)
	}
	if !finalized {
		t.Fatalf("probe did not find the turn terminal: %+v", got)
	}
	if got.StopReason == "" || got.IsError {
		t.Fatalf("probe terminal = %+v, want a completed turn", got)
	}
	if got.Tokens == 0 && !got.UsageKnown {
		t.Fatalf("probe folded no usage: %+v", got)
	}
}
