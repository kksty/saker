package main

import (
	"net/http"
	"testing"
)

// The B (stigmergy) flag is a project manifest switch with a default-off value.
// It must round-trip through the project settings endpoint and stay readable
// while the project is attached (the API and routing read it live).
func TestProjectSwarmFlagDefaultsOffAndPersists(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	p, k := f.attached(t, "Acme", "acme.example")
	if p.SwarmMode() || k.srv.SwarmEnabled() {
		t.Fatal("a new project must not have the B application layer enabled")
	}
	code, out := putProject(t, f.h, p.ID, `{"swarm":true}`)
	if code != http.StatusOK || out["swarm"] != true {
		t.Fatalf("enable = %d %v", code, out)
	}
	if !p.SwarmMode() || !k.srv.SwarmEnabled() {
		t.Fatal("the running project did not pick up the swarm flag")
	}
	if man := readManifest(t, p); !man.Swarm {
		t.Fatal("the manifest did not persist the swarm flag")
	}
	code, out = putProject(t, f.h, p.ID, `{"swarm":false}`)
	if code != http.StatusOK || out["swarm"] != false {
		t.Fatalf("disable = %d %v", code, out)
	}
	if p.SwarmMode() || k.srv.SwarmEnabled() {
		t.Fatal("the running project kept the swarm flag after disabling it")
	}
}
