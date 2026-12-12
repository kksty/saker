package main

import "testing"

// The session write surface is an allowlist, not a denial list: a write route
// added to the API later must stay 404 for harness sessions until it is named
// here. This pins the matcher (including the "*" segment normalization) so a new
// handler cannot become reachable by simply not being in an old deny list.
func TestSessionWriteAllowlistIsDefaultDeny(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		// Documented commander writes.
		{"POST", "/p/p1/api/intents", true},
		{"PATCH", "/p/p1/api/intents/in_1", true},
		{"POST", "/p/p1/api/intents/in_1/run", true},
		{"POST", "/p/p1/api/intents/in_1/say", true},
		{"POST", "/p/p1/api/intents/in_1/operator", true},
		{"PUT", "/p/p1/api/intents/in_1/context", true},
		{"POST", "/p/p1/api/goals/g_1/update", true},
		{"POST", "/p/p1/api/goals/g_1/complete", true},
		{"POST", "/p/p1/api/messages/m_1/retract", false},
		{"POST", "/p/p1/api/operator-requests", true},
		{"PUT", "/p/p1/api/operator-requests/or_1", true},
		{"PUT", "/p/p1/api/state", true},
		{"POST", "/p/p1/api/project/standby", true},
		// Playbook curation is shared by the operator, the commander and the
		// executors: text, archival and retirement are named, while deletion and
		// nominating an entry as world knowledge (kb-candidate) stay operator-only.
		{"PATCH", "/p/p1/api/playbooks/pb_1", true},
		{"POST", "/p/p1/api/playbooks/pb_1/archive", true},
		{"POST", "/p/p1/api/playbooks/pb_1/retire", true},
		{"POST", "/p/p1/api/playbooks/nominate", true},
		// The commander's own time box: set, replaced and cleared by the round.
		{"PUT", "/p/p1/api/commander/deadline", true},
		{"DELETE", "/p/p1/api/commander/deadline", true},
		{"POST", "/p/p1/api/commander/deadline", false},
		// The proposal chain is gone and the routes with it: default-deny keeps
		// every /api/proposals write absent from the session surface.
		{"POST", "/p/p1/api/proposals", false},
		{"POST", "/p/p1/api/proposals/pr_1/approve", false},
		{"POST", "/p/p1/api/proposals/pr_1/dispatch", false},
		{"POST", "/p/p1/api/proposals/pr_1/withdraw", false},
		// Operator-only writes are not named, so they stay invisible.
		{"PUT", "/p/p1/api/documents/scope", false},
		{"POST", "/p/p1/api/goals/g_1/met", false},
		{"POST", "/p/p1/api/project/pause", false},
		{"PUT", "/api/settings", false},
		{"PUT", "/api/settings/gateway", false},
		{"PUT", "/api/settings/guardrail", false},
		{"POST", "/p/p1/api/instructions", false},
		{"PUT", "/p/p1/api/instructions/instruction_1", false},
		{"DELETE", "/p/p1/api/playbooks/pb_1", false},
		{"POST", "/p/p1/api/playbooks/pb_1/kb-candidate", false},
		{"POST", "/p/p1/api/reports", false},
		{"POST", "/p/p1/api/vulns/label", false},
		{"POST", "/api/vulns/label", false},
	} {
		if got := sessionWriteAllowed(tc.method, tc.path); got != tc.want {
			t.Errorf("sessionWriteAllowed(%s %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}
