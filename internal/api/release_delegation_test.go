package api

// Release-build delegation acceptance (docs/02, "发布构建联合验收").
//
// A real cyber-harness process delegates one task per mode (sync/async/fork)
// through its own subagent tool. The scripted provider answers the child turn
// and the parent turn; Saker must observe the child session's terminal state and
// attribute its usage to the parent run exactly once, from the raw AOP events to
// the run/project totals.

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
	"github.com/kksty/saker/internal/skills"
)

type delegationGateway struct {
	mu     sync.Mutex
	issued map[string]bool
	child  map[string]int
}

func newDelegationGateway() *delegationGateway {
	return &delegationGateway{issued: map[string]bool{}, child: map[string]int{}}
}

func (g *delegationGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	all := ""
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
			all += s
			continue
		}
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(m.Content, &parts) == nil {
			for _, part := range parts {
				all += part.Text
			}
		}
	}
	mode := ""
	for _, candidate := range []string{"sync", "async", "fork"} {
		if strings.Contains(all, "SUBTEST-"+candidate) || strings.Contains(all, "CHILD-"+candidate) {
			mode = candidate
		}
	}
	if mode == "" {
		handoffHarnessWriteText(w, req.Stream, "ok")
		return
	}
	childMarker := "CHILD-" + mode
	if strings.Contains(all, childMarker) {
		g.mu.Lock()
		g.child[mode]++
		g.mu.Unlock()
		handoffHarnessWriteText(w, req.Stream, "child completed")
		return
	}
	g.mu.Lock()
	issued := g.issued[mode]
	if !issued {
		g.issued[mode] = true
	}
	g.mu.Unlock()
	if !issued {
		args := fmt.Sprintf(`{"prompt":%q,"mode":%q}`, childMarker, mode)
		handoffHarnessWriteToolCall(w, req.Stream, "call_child_"+mode, "subagent", args)
		return
	}
	handoffHarnessWriteText(w, req.Stream, "parent done")
}

func TestHarnessDelegationModesAttributed(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the release delegation acceptance")
	}

	gateway := newDelegationGateway()
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	for _, mode := range []string{"sync", "async", "fork"} {
		t.Run(mode, func(t *testing.T) {
			s, p := newBindingServer(t)
			dir := filepath.Dir(s.DataDir)
			if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(dir, "fixture.yaml")
			body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
			if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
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

			in, err := p.Store.CreateIntent(model.Intent{Title: "SUBTEST-" + mode, Description: "委托一个子任务"})
			if err != nil {
				t.Fatal(err)
			}
			runID, err := s.StartRun(in.ID)
			if err != nil {
				t.Fatalf("start run: %v", err)
			}
			waitRun(t, p, runID)
			deadline := time.Now().Add(20 * time.Second)
			var run model.Run
			for time.Now().Before(deadline) {
				run, _ = p.Store.GetRun(runID)
				if run.ChildUsage != nil && run.ChildUsage.Tokens > 0 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if run.ChildUsage == nil || run.ChildUsage.Tokens <= 0 {
				t.Fatalf("%s: child usage not attributed: %+v", mode, run.ChildUsage)
			}
			if run.Tokens <= run.ChildUsage.Tokens {
				t.Fatalf("%s: parent total %d does not include child %d", mode, run.Tokens, run.ChildUsage.Tokens)
			}
			if run.Observation == nil || len(run.Observation.Children) == 0 {
				t.Fatalf("%s: no observed child session", mode)
			}
			var child model.ObservedChild
			found := false
			for _, observed := range run.Observation.Children {
				child, found = observed, true
				break
			}
			// The harness names the execution foreground/background and the
			// context fresh/fork; Saker keeps both, so the requested mode is
			// reconstructed from the pair rather than from one field.
			wantRun, wantContext := "foreground", "fresh"
			if mode != "sync" {
				wantRun = "background"
			}
			if mode == "fork" {
				wantContext = "fork"
			}
			if !found || !child.Closed || child.RunMode != wantRun || child.ContextMode != wantContext {
				t.Fatalf("%s: child observation = %+v", mode, child)
			}
			total := summarizeUsage(p.Store.Runs())
			if total.TotalTokens != run.Tokens {
				t.Fatalf("%s: project total %d != run total %d", mode, total.TotalTokens, run.Tokens)
			}
			t.Logf("%s: child tokens=%d run tokens=%d project tokens=%d", mode, run.ChildUsage.Tokens, run.Tokens, total.TotalTokens)
		})
	}
}

