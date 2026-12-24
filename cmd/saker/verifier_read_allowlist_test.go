package main

import (
	"net/http"
	"testing"
)

func TestVerifierReadAllowed(t *testing.T) {
	p := "/p/p1/api"
	cases := []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, p + "/facts", true},
		{http.MethodGet, p + "/facts/f_1", true},
		{http.MethodGet, p + "/facts/f_1/history", true},
		{http.MethodGet, p + "/evidence", true},
		{http.MethodGet, p + "/evidence/e_1", true},
		{http.MethodGet, p + "/runs/r_1/events", true},

		{http.MethodGet, p + "/reviews", false},
		{http.MethodGet, p + "/board", false},
		{http.MethodGet, p + "/intents", false},
		{http.MethodGet, p + "/goals", false},
		{http.MethodGet, p + "/messages", false},
		{http.MethodGet, p + "/runs", false},
		{http.MethodGet, p + "/runs/r_1/output", false},
		{http.MethodGet, p + "/runs/r_1/context", false},
		{http.MethodGet, p + "/runs/r_1/events/tail", false},
		{http.MethodGet, p + "/facts/verify-pending", false},
		{http.MethodPost, p + "/facts/f_1/verify", false},
		{http.MethodPut, p + "/state", false},

		{http.MethodGet, "/api/facts", false},
		{http.MethodGet, "/api/vulns", false},
		{http.MethodGet, "/p/p1/static/index.js", false},
	}
	for _, c := range cases {
		if got := verifierReadAllowed(c.method, c.path); got != c.want {
			t.Errorf("verifierReadAllowed(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
