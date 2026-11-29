package api

// Capability boundary: the harness binds one workspace to a session for its
// lifetime. A continued turn that asks for another case is rejected even though
// the AOP WorkDir extension travels on the turn. Saker's cross-intent resident
// session would need a harness change (or a new session with a handoff), so this
// probe pins the current contract. Opt in with SAKER_HARNESS_BIN and
// SAKER_SCAN_BIN.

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

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/host"
)

type workspaceGateway struct {
	mu      sync.Mutex
	prompts []string
	results []string
	issued  int
}

func (g *workspaceGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	lastUser, toolResult := "", ""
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
			toolResult = text
		case "user":
			if strings.TrimSpace(text) != "" {
				lastUser = text
			}
		}
	}
	if strings.TrimSpace(toolResult) != "" {
		g.mu.Lock()
		g.results = append(g.results, toolResult)
		g.mu.Unlock()
	}
	if strings.TrimSpace(lastUser) != "" {
		g.mu.Lock()
		g.prompts = append(g.prompts, lastUser)
		g.mu.Unlock()
	}
	if strings.Contains(toolResult, "MARKER-A") || strings.Contains(toolResult, "MARKER-B") {
		handoffHarnessWriteText(w, req.Stream, "done")
		return
	}
	// One bash call per turn; the second request carries the tool result and is
	// answered above.
	g.mu.Lock()
	g.issued++
	issue := g.issued
	g.mu.Unlock()
	if issue > 8 {
		handoffHarnessWriteText(w, req.Stream, "protocol loop")
		return
	}
	command := "cat workspace-marker.txt"
	handoffHarnessWriteToolCall(w, req.Stream, fmt.Sprintf("call_%d", issue), "bash", `{"command":`+handoffHarnessJSONString(command)+`}`)
}

func (g *workspaceGateway) snapshot() ([]string, []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.prompts...), append([]string(nil), g.results...)
}

func TestHarnessSessionRejectsWorkDirSwitch(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the per-turn workdir probe")
	}

	gateway := &workspaceGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	root := t.TempDir()
	dirA := filepath.Join(root, "cases", "in_a")
	dirB := filepath.Join(root, "cases", "in_b")
	for dir, marker := range map[string]string{dirA: "MARKER-A\n", dirB: "MARKER-B\n"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "workspace-marker.txt"), []byte(marker), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(root, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	h, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: root, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_"}, ReadyTimeout: 45 * time.Second,
		RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start real harness: %v", err)
	}
	defer h.Stop()

	client := aop.New(h.Endpoint(), h.Token())
	conn, err := client.Dial(ctx)
	if err != nil {
		t.Fatalf("dial harness: %v", err)
	}
	defer conn.Close()
	sess, err := conn.OpenSession(ctx, h.Agent(), "workspace probe", dirA)
	if err != nil {
		t.Fatalf("open session in A: %v", err)
	}
	if err := conn.Watch(ctx, sess.GetId(), ""); err != nil {
		t.Fatalf("watch session: %v", err)
	}
	waitTurnError := func(label string) error {
		for {
			select {
			case ev := <-conn.Events():
				if te := ev.GetTurnEnded(); te != nil && ev.GetSessionId() == sess.GetId() {
					t.Logf("%s turn ended: stop=%q err=%v", label, te.GetStopReason(), te.GetError())
					if e := te.GetError(); e != nil {
						return fmt.Errorf("%s", e.GetMessage())
					}
					return nil
				}
			case <-ctx.Done():
				t.Fatalf("%s: turn did not end: %v", label, ctx.Err())
			}
		}
	}
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = conn.CloseSession(cctx, sess.GetId(), "probe done")
	}()

	if _, err := conn.RunTurnOpts(ctx, sess.GetId(), "t1", "first: read the workspace marker", aop.TurnOptions{WorkDir: dirA}); err != nil {
		t.Fatalf("turn in A: %v", err)
	}
	if err := waitTurnError("first"); err != nil {
		t.Fatalf("first turn failed: %v", err)
	}
	receiptB, err := conn.RunTurnOpts(ctx, sess.GetId(), "t2", "second: read the workspace marker", aop.TurnOptions{Continue: true, WorkDir: dirB})
	if err != nil {
		t.Fatalf("turn in B: %v", err)
	}
	t.Logf("turn B receipt: %+v", receiptB)
	turnErr := waitTurnError("second")
	if turnErr == nil {
		t.Fatalf("continued turn switched to case B; the harness contract changed (cross-intent sessions may now be possible)")
	}
	if !strings.Contains(turnErr.Error(), "session already runs in workspace") {
		t.Fatalf("unexpected refusal: %v", turnErr)
	}
	prompts, results := gateway.snapshot()
	t.Logf("prompts=%v results=%q", prompts, results)
	sawA := false
	for _, result := range results {
		if strings.Contains(result, "MARKER-A") {
			sawA = true
		}
		if strings.Contains(result, "MARKER-B") {
			t.Fatalf("the host ran a turn in case B: results=%q", results)
		}
	}
	if !sawA {
		t.Fatalf("first turn did not read case A: results=%q", results)
	}
}
