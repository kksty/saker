package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
)

// D109: harness sessions (commander and executors) authenticate with their own
// token and see only the battlefield surface. Operator-only routes are absent
// (404, not 403) so a probing model learns nothing; the operator keeps the full
// API through the login token/cookie.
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

	// The engagement surface: board, ledger, dispatch, collaboration and the
	// knowledge/tier lookups the commander skill documents.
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
		{http.MethodPost, "/p/p1/api/context/ack"},
		{http.MethodGet, "/p/p1/api/graph"},
		{http.MethodGet, "/p/p1/api/experience"},
		{http.MethodGet, "/p/p1/api/focus?intent=in_1"},
		{http.MethodGet, "/p/p1/api/resources"},
		{http.MethodGet, "/p/p1/api/communication"},
		{http.MethodPut, "/p/p1/api/intents/in_1/context"},
		{http.MethodGet, "/p/p1/api/retrieval/status"},
		{http.MethodPost, "/p/p1/api/retrieval/index"},
		{http.MethodGet, "/p/p1/api/goals"},
		{http.MethodPost, "/p/p1/api/goals/g_1/complete"},
		// A commander round may rewrite or close a goal only by citing the
		// operator message that asked for it; the handler checks the citation,
		// the live commander run and the operator recipient (docs/01 §3).
		{http.MethodPost, "/p/p1/api/goals/g_1/update"},
		{http.MethodPost, "/p/p1/api/goals/g_1/close"},
		{http.MethodGet, "/p/p1/api/playbooks"},
		{http.MethodGet, "/p/p1/api/playbooks/pb_1/history"},
		{http.MethodPost, "/p/p1/api/playbooks/nominate"},
		// Curation of the project's knowledge table acts on every entry, not on
		// the caller's own: text, archival (both directions) and retirement are
		// on the commander's surface. Deletion and nominating an entry as world
		// knowledge are not.
		{http.MethodPatch, "/p/p1/api/playbooks/pb_1"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/archive"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/retire"},
		{http.MethodGet, "/p/p1/api/runs"},
		{http.MethodGet, "/p/p1/api/runs/r_1/events"},
		{http.MethodGet, "/p/p1/api/messages"},
		{http.MethodGet, "/p/p1/api/participants"},
		// The commander note is served on this same base to the commander's
		// per-session identity; an executor's identity gets the same 404 as a
		// missing route (TestExecutorCredentialReadsBattlefieldOnly).
		{http.MethodGet, "/p/p1/api/state"},
		{http.MethodPut, "/p/p1/api/state"},
		// The commander's own deadline is planning state like the note: read,
		// replaced and cleared by the commander identity only.
		{http.MethodGet, "/p/p1/api/commander/deadline"},
		{http.MethodPut, "/p/p1/api/commander/deadline"},
		{http.MethodDelete, "/p/p1/api/commander/deadline"},
		// The commander's own global stop request: the one /api/project/ action a
		// harness session may take. Pause/resume/append-goal stay operator-only.
		// Visibility is not success: the handler additionally requires a commander
		// attribution and a live commander round (declarative boundary, D78).
		{http.MethodPost, "/p/p1/api/project/standby"},
		{http.MethodGet, "/api/kb?q=smtp"},
		// The commander nominates world knowledge on the project face. The
		// write allowlist names it: agentRouteHidden only speaks for reads, so
		// without this entry the nomination the commander skill documents was
		// visible to every check and still answered 404 at the gate.
		{http.MethodPost, "/p/p1/api/kb/candidates"},
	}
	for _, tc := range visible {
		if got := do(agent.Token, tc.method, tc.path); got != http.StatusNoContent {
			t.Errorf("agent %s %s = %d, want the handler", tc.method, tc.path, got)
		}
	}

	// Operator controls and delivery surfaces are not part of the agent's API.
	hidden := []struct{ method, path string }{
		{http.MethodPost, "/p/p1/api/instructions"},
		{http.MethodPut, "/p/p1/api/instructions/instruction_1"},
		// One operator text entry: harness sessions receive its effects as
		// messages/instructions/focus, never as a second control surface.
		{http.MethodPost, "/p/p1/api/directives"},
		// The three project documents are the operator's; the write allowlist does
		// not name them, so they stay absent even for a commander session.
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
		// The operator's console inbox and its read cursor are control-plane
		// workflow, not the battlefield: a commander already receives operator
		// text through messages/instructions. Closeout asks the commander for
		// one evidence-gated round, so starting it is an operator action too.
		{http.MethodGet, "/api/operator-messages"},
		{http.MethodGet, "/p/p1/api/ioa/stream"},
		{http.MethodPost, "/api/operator-messages/seen"},
		{http.MethodPost, "/api/project/closeout"},
		{http.MethodPost, "/p/p1/api/project/closeout"},
		// Node setup hands out the Hub shell credential; only an explicit
		// operator request may read it.
		{http.MethodGet, "/api/nodes/join"},
		{http.MethodGet, "/p/p1/api/nodes/join"},
		{http.MethodGet, "/api/models"},
		{http.MethodGet, "/api/model-catalogue"},
		{http.MethodGet, "/api/projects"},
		{http.MethodPut, "/api/projects/p1"},
		// Whole-project transfer is operator-only: an agent can read the
		// battlefield, not copy the engagement or replace it with an archive.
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
		// Appending a goal and re-arming a parked project is an operator decision;
		// a harness session only sees the resulting goal and dispatch. It stays on
		// the same operator-only project surface as pause/resume.
		{http.MethodPost, "/api/project/append-goal"},
		{http.MethodPost, "/p/p1/api/project/append-goal"},
		{http.MethodPost, "/api/hint"},
		{http.MethodPost, "/api/spawn"},
		{http.MethodGet, "/api/workers"},
		{http.MethodPost, "/api/workers/w_1/kill"},
		// The vulnerability library and its labels are operator-only; project
		// sessions (commander or executor) must not see any of these routes.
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
		// The evidence library and a fact's version history are operator reads:
		// listEvidence, serveEvidence and factHistory refuse every harness
		// session at the handler. The gate answers the same 404, so the surface
		// and the handlers agree instead of passing a request that can only
		// fail. Sessions reach a fact's evidence rows through the fact itself.
		{http.MethodGet, "/p/p1/api/evidence"},
		{http.MethodGet, "/p/p1/api/evidence/ev_1"},
		{http.MethodGet, "/p/p1/api/facts/f_1/history"},
		{http.MethodDelete, "/p/p1/api/playbooks/pb_1"},
		{http.MethodPost, "/p/p1/api/playbooks/pb_1/kb-candidate"},
		{http.MethodPost, "/p/p1/api/retrieval/unknown"},
		// The proposal chain is gone: an executor registers a pending intent
		// through the same `/api/intents` handler the commander uses, so no
		// proposal route exists on either base.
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

	// Executors must also get 404 on every vulnerability library route.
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

	// A session credential is bound to its own project: the same token cannot
	// address another project's surface, which is what the removed instance-wide
	// agent token used to allow.
	foreign := sessionCredential(t, registry, "p2")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/p/p1/api/board"},
		{http.MethodGet, "/p/p1/api/facts"},
	} {
		if got := do(foreign.Token, tc.method, tc.path); got != http.StatusNotFound {
			t.Errorf("foreign project %s %s = %d, want 404", tc.method, tc.path, got)
		}
	}

	// Neither credential (or a wrong one) is still a 401: the hidden routes are
	// not a way around authentication.
	for _, token := range []string{"", "not-a-token"} {
		if got := do(token, http.MethodGet, "/api/settings"); got != http.StatusUnauthorized {
			t.Errorf("token %q GET /api/settings = %d, want 401", token, got)
		}
	}
}

// The gate used to answer 404 for the commander's playbook retirement while the
// handler's comment called it "operator/commander curation": the write allowlist
// named the nomination but not the retirement, so the comment promised a route
// the surface did not have. This pins the whole path — gate, attribution and
// handler — so the two cannot drift apart again.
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

// The host environment is what every harness session inherits. It carries the
// model's variables, the session shell init path and the Python defaults, and no
// credential at all: a token there would belong to the executors too. The
// init script exports each session's own token from its case at shell start.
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
	// BASH_ENV is how the session shell gets $SAKER_AUTH/$SAKER_BATTLE; the path must
	// be POSIX-style for Git Bash.
	if !strings.Contains(joined, "BASH_ENV=data/harness/session-env.sh") {
		t.Fatalf("host env lost the session shell init: %v", env)
	}
}

// The harness's benchmark contract is not a Saker role: its identity,
// Authorization Context and Key Principles sections describe a job this
// platform never dispatches, and its OKF reporting interface duplicates the
// ledger's own finding path. The scan process removes that contract for every
// session from the host environment, and the rest of the exclusion list is a
// deployment setting: inherited and operator-provided names must merge with the
// Saker-owned entry instead of replacing it (the previous hostEnv only looked at
// the model env, so an inherited list lost and a model-env list was replaced).
func TestHostEnvMergesTheExclusionListWithBenchmark(t *testing.T) {
	t.Setenv("CYBER_EXCLUDE_TOOLS", "")
	defaultEnv := hostEnv([]string{"CYBER_MODEL=m1"}, "")
	joined := strings.Join(defaultEnv, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=benchmark") {
		t.Fatalf("host env must exclude the harness benchmark contract: %v", defaultEnv)
	}

	// A model-env list is merged, not replaced.
	merged := hostEnv([]string{"CYBER_EXCLUDE_TOOLS=subagent"}, "")
	joined = strings.Join(merged, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=subagent,benchmark") {
		t.Fatalf("model-env exclusion list did not merge with benchmark: %v", merged)
	}
	if strings.Count(joined, "CYBER_EXCLUDE_TOOLS=") != 1 {
		t.Fatalf("duplicate CYBER_EXCLUDE_TOOLS entries: %v", merged)
	}

	// An inherited list is merged too: the host process may be started from a
	// shell that already excludes tools.
	t.Setenv("CYBER_EXCLUDE_TOOLS", "ioa")
	inherited := hostEnv([]string{"CYBER_EXCLUDE_TOOLS=subagent"}, "")
	joined = strings.Join(inherited, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=ioa,subagent,benchmark") {
		t.Fatalf("inherited exclusion list did not merge: %v", inherited)
	}
	if strings.Count(joined, "CYBER_EXCLUDE_TOOLS=") != 1 {
		t.Fatalf("duplicate CYBER_EXCLUDE_TOOLS entries: %v", inherited)
	}

	// Duplicates fold case-insensitively; the inherited spelling is kept once.
	t.Setenv("CYBER_EXCLUDE_TOOLS", "Benchmark,ioa")
	folded := hostEnv(nil, "")
	joined = strings.Join(folded, "\n")
	if !strings.Contains(joined, "CYBER_EXCLUDE_TOOLS=Benchmark,ioa") || strings.Count(joined, "CYBER_EXCLUDE_TOOLS=") != 1 {
		t.Fatalf("exclusion list was not deduplicated: %v", folded)
	}
}

// Windows toolchains default to the ANSI code page; a session that reads a UTF-8
// file without an explicit encoding must not have to discover that per command.
// The defaults are UTF-8 mode, and an operator-provided value still wins.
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
