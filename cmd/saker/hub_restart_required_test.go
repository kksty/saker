package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/settings"
)

func TestSettingsSaveWithOnlyRestartableConfigRestartsLocalHost(t *testing.T) {
	h, _ := offlineRetentionHub(t)
	h.cfg.LocalHost = &host.Host{}
	var calls int
	var forced bool
	h.localHostUpdate = func(_, _, _ []string, restartRequired bool) bool {
		calls++
		forced = restartRequired
		return true
	}
	rec := settingsPUT(t, h, `{"base_url":"http://fast:8080","model":"fast-model",
		"traffic_body_retention_bytes":4294967296}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings save = %d %s", rec.Code, rec.Body.String())
	}
	var view settings.View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !forced {
		t.Fatalf("host update calls=%d restartRequired=%v, want one forced restart", calls, forced)
	}
	if view.Applied != "restart" || view.RequiresRestart || !strings.Contains(view.RestartReason, "scan") {
		t.Fatalf("restart hint = applied %q requires_restart %v reason %q", view.Applied, view.RequiresRestart, view.RestartReason)
	}
}

func TestGuardrailStyleConfigSaveForcesLocalHostRestartWithUnchangedModel(t *testing.T) {
	h, _ := singleModelHub(t)
	h.cfg.DataDir = t.TempDir()
	h.cfg.Nodes = nil
	h.cfg.LocalHost = &host.Host{}
	var calls int
	var forced bool
	h.localHostUpdate = func(_, _, _ []string, restartRequired bool) bool {
		calls++
		forced = restartRequired
		return true
	}
	applied, requiresRestart, reason, err := h.applyModelPath(h.settings.Effective(), false, "守门策略在本机执行节点启动时加载")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !forced {
		t.Fatalf("host update calls=%d restartRequired=%v, want one forced restart", calls, forced)
	}
	if applied != "restart" || requiresRestart || reason == "" {
		t.Fatalf("restart hint = %q/%v/%q", applied, requiresRestart, reason)
	}
}
