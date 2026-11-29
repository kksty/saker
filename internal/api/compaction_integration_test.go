package api

// Real-build acceptance for typed context compaction (docs/02, "AOP typed 压缩
// 及窗口上报"). A real cyber-harness process runs one commander round against a
// scripted provider with a small context window. The harness must decide to
// compact on its own, publish compact_start/compact_end with the typed
// cyber.agent.CompactDetail extension, and report the resolved window in the
// turn usage; Saker must record both.
//
// The gateway scripts *what the model says* (a summary when asked, then a short
// reply); the harness's compaction decision, the extension payload, the window
// report and Saker's decoding are the real ones. Opt in with SAKER_HARNESS_BIN
// and SAKER_SCAN_BIN.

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
	"github.com/kksty/saker/internal/skills"
)

type compactionGateway struct {
	logf func(string, ...any)

	mu        sync.Mutex
	summaries int
	requests  int
	toolCalls int
}

func (g *compactionGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	var text strings.Builder
	for _, message := range req.Messages {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(message, &m) != nil {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			text.WriteString(s)
			continue
		}
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(m.Content, &parts) == nil {
			for _, part := range parts {
				text.WriteString(part.Text)
			}
		}
	}
	all := text.String()
	g.mu.Lock()
	g.requests++
	n := g.requests
	g.mu.Unlock()
	if g.logf != nil && n <= 6 {
		g.logf("gateway: request #%d bytes=%d", n, len(all))
	}

	// The harness asks the same provider for a compact summary before it sends
	// the real turn. That request carries the serialized conversation.
	if strings.Contains(all, "<conversation>") {
		g.mu.Lock()
		g.summaries++
		n := g.summaries
		g.mu.Unlock()
		if g.logf != nil {
			g.logf("gateway: compact summary request #%d (bytes=%d)", n, len(all))
		}
		handoffHarnessWriteText(w, req.Stream, "previous work was summarized for the compacted context")
		return
	}
	if g.summarySeen() > 0 {
		if g.logf != nil {
			g.logf("gateway: post-compaction turn")
		}
		handoffHarnessWriteText(w, req.Stream, "done")
		return
	}
	g.mu.Lock()
	calls := g.toolCalls
	if calls < 16 {
		g.toolCalls++
	}
	g.mu.Unlock()
	if calls < 16 {
		// Each result adds ~1000 estimated tokens; the context crosses the
		// harness's compaction line without any single oversized message.
		handoffHarnessWriteToolCall(w, req.Stream, fmt.Sprintf("call_fill_%d", calls+1), "bash",
			`{"command":"i=0; while [ $i -lt 8000 ]; do printf x; i=$((i+1)); done"}`)
		return
	}
	if !strings.Contains(all, "COMPACTION-SMOKE") {
		// Provider readiness probe before the run.
		handoffHarnessWriteText(w, req.Stream, "ok")
		return
	}
	handoffHarnessWriteText(w, req.Stream, "done")
}

func (g *compactionGateway) summarySeen() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.summaries
}

func (g *compactionGateway) requestCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests
}

func TestHarnessCompactionEmitsTypedBoundary(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the real-build compaction acceptance")
	}

	s, _, st := newCommanderServer(t)
	s.Collab = collab.NewRegistry(0)

	gateway := &compactionGateway{logf: t.Logf}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	// A window small enough that the commander skill + brief crosses the
	// compaction line, but large enough that the post-compaction messages fit.
	const window = 24000
	config := filepath.Join(dir, "fixture.yaml")
	configBody := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n      context_window: %d\n", modelSrv.URL, window)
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

	// Padding pushes the estimated context over the threshold; the marker lets
	// the gateway tell the run apart from the readiness probe.
	prompt := withBoardAnchor("COMPACTION-SMOKE")
	res, _, err := s.StartCommander(ctx, prompt, false)
	if err != nil {
		journal, _ := os.ReadFile(filepath.Join(s.DataDir, "runs", res.LedgerRunID+".jsonl"))
		t.Fatalf("commander round: %v (summaries=%d, requests=%d) output=%q state=%q ctx=%d/%d journal=%s",
			err, gateway.summarySeen(), gateway.requestCount(), res.Output, res.LastState, res.ContextTokens, res.ContextWindow, journal)
	}
	if gateway.summarySeen() == 0 {
		t.Fatalf("the real harness never asked for a compact summary; run=%+v", res)
	}
	if !res.Compacted {
		t.Fatalf("typed compact_end was not recorded: %+v", res)
	}
	if res.CompactBefore <= 0 || res.CompactAfter <= 0 || res.CompactAfter >= res.CompactBefore {
		t.Fatalf("compaction measurements = before %d after %d", res.CompactBefore, res.CompactAfter)
	}
	if res.ContextWindow != window {
		t.Fatalf("reported window = %d, want %d", res.ContextWindow, window)
	}

	run, ok := st.GetRun(res.LedgerRunID)
	if !ok {
		t.Fatalf("run %s missing", res.LedgerRunID)
	}
	if !run.Compacted || run.ContextWindow != window {
		t.Fatalf("run row = compacted %v window %d", run.Compacted, run.ContextWindow)
	}
	// The durable locator is copied from the case marker at settle: host URL,
	// agent, native session and the committed AOP cursor must all survive the
	// case file.
	if run.SessionURL == "" || run.SessionAgent == "" || run.SessionCursor == "" || run.SessionID == "" {
		t.Fatalf("durable session pointer missing on run row: %+v", run)
	}
	// The typed boundary is in the run journal, not only in the result object.
	raw, err := os.ReadFile(filepath.Join(s.DataDir, "runs", res.LedgerRunID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	journal := string(raw)
	if !strings.Contains(journal, `"state":"compact_end"`) || !strings.Contains(journal, `"compact":{`) ||
		!strings.Contains(journal, `"tokens_before":`) || !strings.Contains(journal, `"tokens_after":`) {
		t.Fatalf("run journal has no typed compact boundary:\n%s", journal)
	}
	t.Logf("real-build compaction: summaries=%d requests=%d %d→%d kept=%d window=%d",
		gateway.summarySeen(), gateway.requestCount(), res.CompactBefore, res.CompactAfter, res.CompactKept, res.ContextWindow)
}
