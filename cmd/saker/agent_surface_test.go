package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
)

func TestAgentTokenSeesOnlyTheBattlefield(t *testing.T) {
	const console = "console-token"
	registry := collab.NewRegistry(time.Hour)
	agent := sessionCredential(t, registry, "p1")
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h := withConsoleAuth(ok, console, registry)

	do := func(token, method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	visible := []struct{ method, path string }{
		{http.MethodGet, "/p/p1/api/instructions"},
		{http.MethodGet, "/p/p1/api/instructions/instruction_1"},
		{http.MethodGet, "/p/p1/api/instructions/instruction_1/history"},
		{http.MethodPost, "/p/p1/api/instructions/instruction_1/ack"},
		{http.MethodGet, "/p/p1/api/board"},
		{http.MethodGet, "/p/p1/api/intents"},
		{http.MethodPost, "/p/p1/api/intents"},
		{http.MethodPatch, "/p/p1/api/intents/in_1"},
		{http.MethodPost, "/p/p1/api/intents/in_1/retry"},
		{http.MethodGet, "/p/p1/api/facts"},
		{http.MethodGet, "/p/p1/api/facts/f_1"},
		{http.MethodGet, "/p/p1/api/changes"},
		{http.MethodGet, "/p/p1/api/context"},
		{http.MethodGet, "/p/p1/api/time"},
		{http.MethodPost, "/p/p1/api/context/ack"},
		{http.MethodGet, "/p/p1/api/graph"},
		{http.MethodGet, "/p/p1/api/experience"},
		{http.MethodGet, "/p/p1/api/focus?intent=in_1"},
		{http.MethodGet, "/p/p1/api/resources"},
		{http.MethodGet, "/p/p1/api/communication"},
		{http.MethodPut, "/p/p1/api/intents/in_1/context"},
		{http.MethodPut, "/p/p1/api/intents/in_1/parent"},
		{http.MethodGet, "/p/p1/api/retrieval/status"},
		{http.MethodPost, "/p/p1/api/retrieval/index"},
		{http.MethodGet, "/p/p1/api/goals"},
		{http.MethodPost, "/p/p1/api/goals/g_1/complete"},
		{http.MethodPost, "/p/p1/api/goals/g_1/close"},
		{http.MethodGet, "/p/p1/api/playbooks"},
		{http.MethodGet, "/p/p1/api/playbooks/pb_1/history"},
		{http.MethodPost, "/p/p1/api/playbooks/nominate"},
		{http.MethodPatch, "/p/p1/api/playbooks/pb_1"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/archive"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/retire"},
		{http.MethodGet, "/p/p1/api/runs"},
		{http.MethodGet, "/p/p1/api/runs/r_1/events"},
		{http.MethodGet, "/p/p1/api/messages"},
		{http.MethodGet, "/p/p1/api/participants"},
		{http.MethodGet, "/p/p1/api/state"},
		{http.MethodPut, "/p/p1/api/state"},
		{http.MethodGet, "/p/p1/api/commander/deadline"},
		{http.MethodPut, "/p/p1/api/commander/deadline"},
		{http.MethodDelete, "/p/p1/api/commander/deadline"},
		{http.MethodPost, "/p/p1/api/project/standby"},
		{http.MethodGet, "/api/kb?q=smtp"},
		{http.MethodPost, "/p/p1/api/kb/candidates"},
	}
	for _, tc := range visible {
		if got := do(agent.Token, tc.method, tc.path); got != http.StatusNoContent {
			t.Errorf("agent %s %s = %d, want the handler", tc.method, tc.path, got)
		}
	}

	hidden := []struct{ method, path string }{
		{http.MethodPost, "/p/p1/api/instructions"},
		{http.MethodPut, "/p/p1/api/instructions/instruction_1"},
		{http.MethodPost, "/p/p1/api/directives"},
		{http.MethodPut, "/p/p1/api/documents/scope"},
		{http.MethodPut, "/p/p1/api/documents/goal"},
		{http.MethodPost, "/p/p1/api/goals/g_1/met"},
		{http.MethodGet, "/p/p1/api/reports"},
		{http.MethodPost, "/p/p1/api/reports"},
		{http.MethodGet, "/p/p1/api/reports/precheck"},
		{http.MethodGet, "/p/p1/api/reports/rp_1"},
		{http.MethodGet, "/p/p1/api/reports/rp_1/file"},
		{http.MethodGet, "/p/p1/api/reviews"},
		{http.MethodPost, "/p/p1/api/facts/f_1/verify"},
		{http.MethodPost, "/p/p1/api/facts/f_1/review"},
		{http.MethodPost, "/p/p1/api/facts/verify-pending"},
		{http.MethodGet, "/api/settings"},
		{http.MethodPut, "/api/settings"},
		{http.MethodGet, "/api/operator-messages"},
		{http.MethodGet, "/p/p1/api/ioa/stream"},
		{http.MethodPost, "/api/operator-messages/seen"},
		{http.MethodPost, "/api/project/closeout"},
		{http.MethodPost, "/p/p1/api/project/closeout"},
		{http.MethodGet, "/api/nodes/join"},
		{http.MethodGet, "/p/p1/api/nodes/join"},
		{http.MethodGet, "/api/models"},
		{http.MethodGet, "/api/model-catalogue"},
		{http.MethodGet, "/api/projects"},
		{http.MethodPut, "/api/projects/p1"},
		{http.MethodPost, "/api/projects/p1/export"},
		{http.MethodGet, "/api/exports/p1.sakerproj"},
		{http.MethodPost, "/api/projects/import"},
		{http.MethodGet, "/api/fleet"},
		{http.MethodGet, "/api/nodes"},
		{http.MethodGet, "/api/decisions"},
		{http.MethodPost, "/api/decide"},
		{http.MethodPost, "/api/decider/pause"},
		{http.MethodPost, "/api/decider/resume"},
		{http.MethodPost, "/api/project/pause"},
		{http.MethodPost, "/api/project/resume"},
		{http.MethodPost, "/api/hint"},
		{http.MethodPost, "/api/spawn"},
		{http.MethodGet, "/api/workers"},
		{http.MethodPost, "/api/workers/w_1/kill"},
		{http.MethodGet, "/api/vulns"},
		{http.MethodGet, "/api/vulns/export"},
		{http.MethodPost, "/api/vulns/label"},
		{http.MethodGet, "/api/vulns/evidence/x"},
		{http.MethodPost, "/api/traffic/import"},
		{http.MethodPost, "/api/assets/import"},
		{http.MethodPost, "/api/pocs/import"},
		{http.MethodPost, "/api/bundles/export"},
		{http.MethodGet, "/api/bundles/b1"},
		{http.MethodGet, "/api/version"},
		{http.MethodGet, "/p/p1/api/graph/export"},
		{http.MethodGet, "/p/p1/api/evidence"},
		{http.MethodGet, "/p/p1/api/evidence/ev_1"},
		{http.MethodGet, "/p/p1/api/facts/f_1/history"},
		{http.MethodDelete, "/p/p1/api/playbooks/pb_1"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/kb-candidate"},
		{http.MethodPost, "/p/p1/api/retrieval/unknown"},
		{http.MethodGet, "/p/p1/api/proposals"},
		{http.MethodGet, "/p/p1/api/proposals/pr_1"},
		{http.MethodPost, "/p/p1/api/proposals"},
		{http.MethodPost, "/p/p1/api/proposals/pr_1/withdraw"},
		{http.MethodPost, "/p/p1/api/proposals/pr_1/approve"},
		{http.MethodPost, "/p/p1/api/proposals/pr_1/reject"},
		{http.MethodPost, "/p/p1/api/proposals/pr_1/dispatch"},
	}
	for _, tc := range hidden {
		if got := do(agent.Token, tc.method, tc.path); got != http.StatusNotFound {
			t.Errorf("agent %s %s = %d, want 404 (route not exposed)", tc.method, tc.path, got)
		}
		if got := do(console, tc.method, tc.path); got != http.StatusNoContent {
			t.Errorf("operator %s %s = %d, want the handler", tc.method, tc.path, got)
		}
	}

	executor, err := registry.Issue(collab.Identity{
		ProjectID:     "p1",
		ParticipantID: "pt_in_x",
		IntentID:      "in_x",
		RunID:         "r_exec",
	})
	if err != nil {
		t.Fatalf("issue executor credential: %v", err)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/vulns"},
		{http.MethodGet, "/api/vulns/export"},
		{http.MethodPost, "/api/vulns/label"},
		{http.MethodGet, "/api/vulns/evidence/x"},
	} {
		if got := do(executor.Token, tc.method, tc.path); got != http.StatusNotFound {
			t.Errorf("executor %s %s = %d, want 404", tc.method, tc.path, got)
		}
	}

	foreign := sessionCredential(t, registry, "p2")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/p/p1/api/board"},
		{http.MethodGet, "/p/p1/api/facts"},
	} {
		if got := do(foreign.Token, tc.method, tc.path); got != http.StatusNotFound {
			t.Errorf("foreign project %s %s = %d, want 404", tc.method, tc.path, got)
		}
	}

	for _, token := range []string{"", "not-a-token"} {
		if got := do(token, http.MethodGet, "/api/settings"); got != http.StatusUnauthorized {
			t.Errorf("token %q GET /api/settings = %d, want 401", token, got)
		}
	}
}

func TestCommanderSessionReachesPlaybookRetire(t *testing.T) {
	const console = "console-token"
	registry := collab.NewRegistry(time.Hour)
	commander := sessionCredential(t, registry, "p1")
	var actor string
	protected := newConsoleAuth(console, registry).wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor = r.Header.Get("X-Saker-Actor")
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, "/p/p1/api/playbooks/pb_1/retire", nil)
	req.Header.Set("Authorization", "Bearer "+commander.Token)
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("commander POST playbooks/pb_1/retire = %d, want the handler", rec.Code)
	}
	if actor != collab.CommanderID {
		t.Fatalf("retire reached the handler attributed to %q", actor)
	}
}

func TestHostEnvCarriesNoCredential(t *testing.T) {
	env := hostEnv([]string{"CYBER_MODEL=m1"}, filepath.Join("data", "harness", "session-env.sh"))
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "SAKER_CONSOLE_TOKEN") || strings.Contains(joined, "SAKER_AGENT_TOKEN=") {
		t.Fatalf("host env carries a credential: %v", env)
	}
	if !strings.Contains(joined, "CYBER_MODEL=m1") {
		t.Fatalf("host env lost the model env: %v", env)
	}
	if strings.Contains(joined, "CYBER_IOA_SEND_DISABLED") {
		t.Fatalf("host env must not disable native IOA sending: %v", env)
	}
	if !strings.Contains(joined, "BASH_ENV=data/harness/session-env.sh") {
		t.Fatalf("host env lost the session shell init: %v", env)
	}
}

func TestHostEnvSetsEmbeddedRoleAndKeepsToolExclusions(t *testing.T) {
	t.Setenv("CYBER_EXCLUDE_TOOLS", "")
	defaultEnv := hostEnv([]string{"CYBER_MODEL=m1"}, "")
	joined := strings.Join(defaultEnv, "\n")
	if !strings.Contains(joined, "CYBER_AGENT_ROLE=embedded") || strings.Count(joined, "CYBER_AGENT_ROLE=") != 1 {
		t.Fatalf("host env must select the embedded role once: %v", defaultEnv)
	}
	if strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=") {
		t.Fatalf("host env must not use the tool exclusion list for the role contract: %v", defaultEnv)
	}

	merged := hostEnv([]string{"CYBER_EXCLUDE_TOOLS=subagent"}, "")
	joined = strings.Join(merged, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=subagent") {
		t.Fatalf("model-env tool exclusion was lost: %v", merged)
	}
	if strings.Count(joined, "CYBER_EXCLUDE_TOOLS=") != 1 {
		t.Fatalf("duplicate CYBER_EXCLUDE_TOOLS entries: %v", merged)
	}

	t.Setenv("CYBER_EXCLUDE_TOOLS", "ioa")
	inherited := hostEnv([]string{"CYBER_EXCLUDE_TOOLS=subagent"}, "")
	joined = strings.Join(inherited, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=ioa,subagent") {
		t.Fatalf("inherited exclusion list did not merge: %v", inherited)
	}
	if strings.Count(joined, "CYBER_EXCLUDE_TOOLS=") != 1 {
		t.Fatalf("duplicate CYBER_EXCLUDE_TOOLS entries: %v", inherited)
	}

	t.Setenv("CYBER_EXCLUDE_TOOLS", "Benchmark,ioa")
	folded := hostEnv(nil, "")
	joined = strings.Join(folded, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=ioa") || strings.Contains(joined, "benchmark") || strings.Contains(joined, "Benchmark") {
		t.Fatalf("benchmark must not ride the tool exclusion list: %v", folded)
	}

	overridden := hostEnv([]string{"CYBER_AGENT_ROLE=benchmark"}, "")
	joined = strings.Join(overridden, "\n")
	if !strings.Contains(joined, "CYBER_AGENT_ROLE=embedded") || strings.Count(joined, "CYBER_AGENT_ROLE=") != 1 || strings.Contains(joined, "CYBER_AGENT_ROLE=benchmark") {
		t.Fatalf("existing role key was not replaced by embedded: %v", overridden)
	}
}

func TestHostEnvDefaultsToolchainsToUTF8(t *testing.T) {
	env := hostEnv([]string{"CYBER_MODEL=m1"}, "")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PYTHONUTF8=1") || !strings.Contains(joined, "PYTHONIOENCODING=utf-8") {
		t.Fatalf("host env missing UTF-8 defaults: %v", env)
	}
	overridden := hostEnv([]string{"PYTHONUTF8=0", "PYTHONIOENCODING=gbk"}, "")
	joined = strings.Join(overridden, "\n")
	if !strings.Contains(joined, "PYTHONUTF8=0") || !strings.Contains(joined, "PYTHONIOENCODING=gbk") {
		t.Fatalf("operator values were overwritten: %v", overridden)
	}
	if strings.Count(joined, "PYTHONUTF8=") != 1 {
		t.Fatalf("duplicate PYTHONUTF8 entries: %v", overridden)
	}
}

func TestHostEnvDefaultsReadHelpToLayeredAndAllowsFullOverride(t *testing.T) {
	t.Setenv("SAKER_READ_HELP", "")
	if env := hostEnv(nil, ""); !slices.Contains(env, "SAKER_READ_HELP=layered") {
		t.Fatalf("default read help = %v, want layered", env)
	}
	t.Setenv("SAKER_READ_HELP", "full")
	if env := hostEnv(nil, ""); slices.Contains(env, "SAKER_READ_HELP=layered") {
		t.Fatalf("an ambient explicit full was overwritten by layered: %v", env)
	}
	t.Setenv("SAKER_READ_HELP", "")
	if env := hostEnv([]string{"SAKER_READ_HELP=full"}, ""); !slices.Contains(env, "SAKER_READ_HELP=full") || slices.Contains(env, "SAKER_READ_HELP=layered") {
		t.Fatalf("an explicit model environment full was overwritten: %v", env)
	}
}
