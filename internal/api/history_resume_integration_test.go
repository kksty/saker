package api

// Resume-after-restart acceptance for the durable session locator.
//
// A real commander session runs one round, the Hub/scan processes are stopped,
// the case marker is deleted, and the same session is resumed on a restarted
// host at the old address. Saker must rebuild the marker from the run row and
// continue the same native session. The harness does not yet rebuild an open
// session's messages after a restart (it needs a history snapshot produced by a
// rotation); that gap is logged and tracked under the history item, not
// asserted here.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type historyGateway struct {
	mu       sync.Mutex
	requests []string
}

func (g *historyGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	g.mu.Lock()
	g.requests = append(g.requests, text.String())
	g.mu.Unlock()
	handoffHarnessWriteText(w, req.Stream, "done")
}

func (g *historyGateway) sawBoth(first, second string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, text := range g.requests {
		if strings.Contains(text, first) && strings.Contains(text, second) {
			return true
		}
	}
	return false
}

func (g *historyGateway) saw(marker string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, text := range g.requests {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func TestHarnessResumeAfterRestartRebuildsMarker(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for the resume/history acceptance")
	}

	s, _, st := newCommanderServer(t)
	s.Collab = collab.NewRegistry(0)
	gateway := &historyGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	startHost := func(addr string) *host.Host {
		t.Helper()
		h, err := host.Start(context.Background(), host.Config{
			Bin: bin, NodeBin: scan, Dir: dir, Addr: addr, Args: []string{"--config", config},
			DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
			ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
		})
		if err != nil {
			t.Fatalf("start harness at %q: %v", addr, err)
		}
		return h
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	h := startHost("")
	defer func() { h.Stop() }()
	s.Exec = &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status

	const firstMarker = "HISTORY-REBUILD-MARKER-2f91"
	const secondMarker = "SECOND-ROUND-AFTER-RESTART"
	res, _, err := s.StartCommander(ctx, withBoardAnchor(firstMarker), false)
	if err != nil {
		t.Fatalf("first commander round: %v", err)
	}
	firstRun, ok := st.GetRun(res.LedgerRunID)
	if !ok || firstRun.SessionID == "" || firstRun.SessionURL == "" || firstRun.SessionCursor == "" {
		t.Fatalf("first run did not record the durable pointer: %+v", firstRun)
	}
	oldSession := firstRun.SessionID

	// Stop the host, then lose the case marker: only the run row remains.
	u, err := url.Parse(h.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	h.Stop()
	marker := filepath.Join(s.CommanderDir(), ".saker", "aop-session.json")
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	h2 := startHost(u.Host)
	defer h2.Stop()
	if h2.Endpoint() != h.Endpoint() {
		t.Fatalf("restarted host endpoint = %s, want %s", h2.Endpoint(), h.Endpoint())
	}
	s.Exec = &aopexec.Executor{BaseURL: h2.Endpoint(), Token: h2.Token(), Agent: h2.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h2.Status

	res2, _, err := s.StartCommander(ctx, withBoardAnchor(secondMarker), true)
	if err != nil {
		t.Fatalf("resumed commander round: %v (marker=%v)", err, fileExists(marker))
	}
	secondRun, ok := st.GetRun(res2.LedgerRunID)
	if !ok || secondRun.SessionID != oldSession {
		t.Fatalf("resume moved the session: %+v (want %s)", secondRun, oldSession)
	}
	if !gateway.saw(secondMarker) {
		t.Fatalf("resumed turn was not sent to the provider")
	}
	// The current harness keeps an open session's messages in memory/its own
	// store; after a process restart the resumed turn carries no history
	// snapshot. Record the observed state so the history item has a real-build
	// data point instead of an assumption.
	historyRebuilt := gateway.sawBoth(firstMarker, secondMarker)
	t.Logf("after restart: same provider request carries both rounds = %v (history snapshot gap when false)", historyRebuilt)
	if !fileExists(marker) {
		t.Fatal("durable locator did not rebuild the case marker")
	}
	rebuilt, ok := aopexec.ReadSession(s.CommanderDir())
	if !ok || rebuilt.Session != oldSession {
		t.Fatalf("rebuilt marker = %+v", rebuilt)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
