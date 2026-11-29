package api

// Real-harness acceptance for resident executor sessions. Opt in with
// SAKER_HARNESS_BIN and SAKER_SCAN_BIN, like the other integration tests. A
// local fake model answers each turn; the harness process and AOP transport are
// real. The test proves the host keeps one session across two settled runs, the
// resumed prompt says it is a resident turn, CloseSession really ends it, and the
// next dispatch gets a new session id.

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
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/model"
)

type residentGateway struct {
	mu      sync.Mutex
	prompts []string
}

func (g *residentGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	last := ""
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
		if m.Role == "user" && strings.TrimSpace(text) != "" {
			last = text
		}
	}
	if last != "" {
		g.mu.Lock()
		g.prompts = append(g.prompts, last)
		g.mu.Unlock()
	}
	handoffHarnessWriteText(w, req.Stream, "done")
}

func (g *residentGateway) snapshot() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.prompts...)
}

func TestHarnessResidentSessionSurvivesRunsAndCloses(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the real resident-session acceptance")
	}

	s, p := newBindingServer(t)
	if err := p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
	s.ResidentIdle = time.Hour

	gateway := &residentGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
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
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })

	in, err := p.Store.CreateIntent(model.Intent{Title: "真实宿主驻留", Description: "d", Eval: "留下结果"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("first dispatch = %v", err)
	}
	if !s.WaitIdle(60 * time.Second) {
		t.Fatal("first run did not finish")
	}
	firstRun, _ := p.Store.GetRun(first)
	if firstRun.SessionID == "" {
		t.Fatal("first run has no native session id")
	}
	if prompts := gateway.snapshot(); len(prompts) == 0 {
		t.Fatal("fake model received no prompt")
	}

	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	second, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("second dispatch = %v", err)
	}
	if !s.WaitIdle(60 * time.Second) {
		t.Fatal("second run did not finish")
	}
	secondRun, _ := p.Store.GetRun(second)
	if secondRun.SessionID == "" || secondRun.SessionID != firstRun.SessionID {
		t.Fatalf("resident run session = %q, first = %q; want one host session", secondRun.SessionID, firstRun.SessionID)
	}
	if secondRun.ContinuedFrom != first {
		t.Fatalf("continued_from = %q, want %q", secondRun.ContinuedFrom, first)
	}
	prompts := gateway.snapshot()
	if len(prompts) < 2 || !strings.Contains(prompts[len(prompts)-1], "驻留执行者会话") {
		t.Fatalf("resumed prompt did not identify the resident turn: %q", prompts)
	}

	// Close through the same idle path production uses, then prove the next
	// dispatch gets a new host session instead of a dead pointer.
	past := time.Now().Add(-2 * time.Hour)
	if _, err := p.Store.UpdateRun(second, func(r *model.Run) {
		r.StartedAt = past
		r.EndedAt = &past
	}); err != nil {
		t.Fatal(err)
	}
	s.reapResidentSessions()
	if _, ok := aopexec.ReadSession(filepath.Join(s.CaseRoot, in.ID)); ok {
		t.Fatal("idle close left a resume marker")
	}
	closed, _ := p.Store.GetRun(second)
	if !closed.SessionClosed {
		t.Fatal("idle close did not mark the run pointer closed")
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	third, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("third dispatch = %v", err)
	}
	if !s.WaitIdle(60 * time.Second) {
		t.Fatal("third run did not finish")
	}
	thirdRun, _ := p.Store.GetRun(third)
	if thirdRun.SessionID == "" || thirdRun.SessionID == secondRun.SessionID {
		t.Fatalf("third session = %q, closed = %q; want a new session", thirdRun.SessionID, secondRun.SessionID)
	}
}
