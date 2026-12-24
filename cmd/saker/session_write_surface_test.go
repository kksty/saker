package main

import "testing"

func TestSessionWriteAllowlistIsDefaultDeny(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{"POST", "/p/p1/api/intents", true},
		{"PATCH", "/p/p1/api/intents/in_1", true},
		{"POST", "/p/p1/api/intents/in_1/run", true},
		{"POST", "/p/p1/api/intents/in_1/say", true},
		{"POST", "/p/p1/api/intents/in_1/operator", true},
		{"PUT", "/p/p1/api/intents/in_1/context", true},
		{"PUT", "/p/p1/api/intents/in_1/parent", true},
		{"POST", "/p/p1/api/goals/g_1/update", true},
		{"POST", "/p/p1/api/goals/g_1/complete", true},
		{"POST", "/p/p1/api/messages/m_1/retract", false},
		{"POST", "/p/p1/api/operator-requests", true},
		{"PUT", "/p/p1/api/operator-requests/or_1", true},
		{"PUT", "/p/p1/api/state", true},
		{"POST", "/p/p1/api/project/standby", true},
		{"PATCH", "/p/p1/api/playbooks/pb_1", true},
		{"POST", "/p/p1/api/playbooks/pb_1/archive", true},
		{"POST", "/p/p1/api/playbooks/pb_1/retire", true},
		{"POST", "/p/p1/api/playbooks/nominate", true},
		{"PUT", "/p/p1/api/commander/deadline", true},
		{"DELETE", "/p/p1/api/commander/deadline", true},
		{"POST", "/p/p1/api/commander/deadline", false},
		{"POST", "/p/p1/api/proposals", false},
		{"POST", "/p/p1/api/proposals/pr_1/approve", false},
		{"POST", "/p/p1/api/proposals/pr_1/dispatch", false},
		{"POST", "/p/p1/api/proposals/pr_1/withdraw", false},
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
