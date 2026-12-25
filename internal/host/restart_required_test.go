package host

import (
	"context"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aop"
)

func TestRestartRequiredUpdateRestartsReadyHostWithUnchangedArgs(t *testing.T) {
	dir := t.TempDir()
	var launcher testLauncher
	agents := &testAgents{decide: func(int) ([]aop.Agent, error) { return readyAgents(dir), nil }}
	installSeams(t, &launcher, agents)
	cfg := testHostConfig(t, dir, &testLog{})
	cfg.RetryBackoff = time.Millisecond
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	if got := launcher.count(); got != 1 {
		t.Fatalf("launches = %d, want 1", got)
	}
	if h.Update(cfg.Env, cfg.Args, cfg.Args) {
		t.Fatal("unchanged config without restartRequired reported a restart")
	}
	if got := launcher.count(); got != 1 {
		t.Fatalf("unchanged config launched again: %d", got)
	}

	if !h.Update(cfg.Env, cfg.Args, cfg.Args, true) {
		t.Fatal("restartRequired with unchanged args and env did not report a restart")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (launcher.count() < 2 || !h.Ready()) {
		time.Sleep(time.Millisecond)
	}
	if got := launcher.count(); got != 2 {
		t.Fatalf("launches = %d, want a second launch for the required restart", got)
	}
	if !h.Ready() {
		t.Fatalf("host did not become ready after the required restart: %+v", h.Status())
	}
}
