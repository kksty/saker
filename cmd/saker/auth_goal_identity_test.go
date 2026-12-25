package main

import (
	"net/http"
	"testing"
)

func TestGoalWritesCarryRunIdentity(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/api/goals", false},
		{http.MethodPost, "/api/goals/g_1/update", false},
		{http.MethodPost, "/api/goals/g_1/close", true},
		{http.MethodPost, "/api/goals/g_1/complete", true},
		{http.MethodPost, "/api/goals/g_1/reopen", true},
		{http.MethodPost, "/api/goals/g_1/met", false},
		{http.MethodGet, "/api/goals/g_1/complete", false},
		{http.MethodPost, "/api/intents/in_1/run", false},
		{http.MethodPost, "/api/messages", false},
	}
	for _, c := range cases {
		if got := goalWriteCarriesRunIdentity(c.method, c.path); got != c.want {
			t.Errorf("goalWriteCarriesRunIdentity(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
